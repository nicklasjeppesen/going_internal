package customrouter

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nicklasjeppesen/going_internal/super/customrouter"
)

// Tests for the DI container: factories with parameters (autowiring),
// Resolve, cycles, missing types and concurrent resolving.

// store, repository and notifier are what the factories build.
type store struct{ dsn string }

type repository interface{ Store() *store }

type todoRepository struct{ store *store }

func (r todoRepository) Store() *store { return r.store }

type notifier interface{ Repo() repository }

type pushNotifier struct{ repo repository }

func (n pushNotifier) Repo() repository { return n.repo }

// cycleA and cycleB need each other.
type cycleA interface{ A() }
type cycleB interface{ B() }
type cycleC interface{ C() }

// wantPanic fails the test unless call panics with a message containing every
// one of want.
func wantPanic(t *testing.T, call func(), want ...string) {
	t.Helper()
	defer func() {
		t.Helper()
		recovered := recover()
		if recovered == nil {
			t.Fatalf("expected a panic containing %q", want)
		}
		message := fmt.Sprint(recovered)
		for _, w := range want {
			if !strings.Contains(message, w) {
				t.Fatalf("panic %q, want it to contain %q", message, w)
			}
		}
	}()
	call()
}

func TestFactoriesGetTheirParametersFromTheContainer(t *testing.T) {
	var built atomic.Int32
	container := customrouter.NewContainer().
		Register(func(repo repository) notifier { return pushNotifier{repo} }). // registered before what it needs
		Register(func(s *store) repository { built.Add(1); return todoRepository{s} }).
		Register(func() *store { return &store{dsn: "kontoret.db"} })

	n := customrouter.Resolve[notifier](container)
	if n.Repo().Store().dsn != "kontoret.db" {
		t.Fatalf("notifier: %+v", n)
	}
	// Singletons: the repository the notifier got is the one Resolve gives.
	if repo := customrouter.Resolve[repository](container); repo != n.Repo() || built.Load() != 1 {
		t.Fatalf("the repository must be built once, built %d times", built.Load())
	}
	if customrouter.Resolve[*store](container) != n.Repo().Store() {
		t.Fatal("the store must be a singleton")
	}

	value, ok := container.Resolve(reflect.TypeFor[repository]())
	if !ok || value.Interface() != n.Repo() {
		t.Fatalf("Resolve: %v %v", value, ok)
	}
	if _, ok := container.Resolve(reflect.TypeFor[cycleC]()); ok {
		t.Fatal("Resolve of an unregistered type must be false")
	}
}

func TestResolveOfAnUnregisteredTypePanics(t *testing.T) {
	container := customrouter.NewContainer()
	wantPanic(t, func() { customrouter.Resolve[repository](container) }, "nothing is registered", "repository")
}

func TestAMissingParameterPanicsWithTheFactoryAndTheType(t *testing.T) {
	container := customrouter.NewContainer().
		Register(func(repo repository) notifier { return pushNotifier{repo} }).
		Register(func(s *store) repository { return todoRepository{s} })

	wantPanic(t, func() { customrouter.Resolve[notifier](container) },
		"the factory for customrouter.repository needs *customrouter.store", "not registered",
		"customrouter.notifier → customrouter.repository → *customrouter.store")
}

func TestACyclePanicsWithTheChain(t *testing.T) {
	container := customrouter.NewContainer().
		Register(func(cycleB) cycleA { return nil }).
		Register(func(cycleC) cycleB { return nil }).
		Register(func(cycleA) cycleC { return nil })

	wantPanic(t, func() { customrouter.Resolve[cycleA](container) },
		"dependency cycle: customrouter.cycleA → customrouter.cycleB → customrouter.cycleC → customrouter.cycleA")
}

func TestResolveIsSafeForConcurrentUse(t *testing.T) {
	var built atomic.Int32
	container := customrouter.NewContainer().
		Register(func() *store { built.Add(1); return &store{} }).
		Register(func(s *store) repository { built.Add(1); return todoRepository{s} }).
		Register(func(repo repository) notifier { built.Add(1); return pushNotifier{repo} })

	var wg sync.WaitGroup
	results := make([]notifier, 50)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				results[i] = customrouter.Resolve[notifier](container)
			} else {
				customrouter.Resolve[repository](container)
				results[i] = customrouter.Resolve[notifier](container)
			}
		}()
	}
	wg.Wait()
	for _, n := range results {
		if n != results[0] {
			t.Fatal("every goroutine must get the same notifier")
		}
	}
	if built.Load() != 3 {
		t.Fatalf("each factory must run once, %d calls", built.Load())
	}
}

func TestZeroArgumentFactoriesStillWork(t *testing.T) {
	container := customrouter.NewContainer().Register(func() repository { return todoRepository{&store{dsn: "x"}} })
	if customrouter.Resolve[repository](container).Store().dsn != "x" {
		t.Fatal("zero-argument factory")
	}
	wantPanic(t, func() { container.Register(func() (repository, error) { return nil, nil }) }, "exactly one value")
	wantPanic(t, func() { container.Register(42) }, "expects a func")
}

// notifierController gets an autowired dependency through Loader.
type notifierController struct{ notifier notifier }

func (c *notifierController) Loader(n notifier) *notifierController {
	c.notifier = n
	return c
}

func TestLoaderGetsAutowiredDependencies(t *testing.T) {
	container := customrouter.NewContainer().
		Register(func() *store { return &store{dsn: "loader"} }).
		Register(func(s *store) repository { return todoRepository{s} }).
		Register(func(repo repository) notifier { return pushNotifier{repo} })

	c := customrouter.ResolveDependencies(container, &notifierController{}).(*notifierController)
	if c.notifier.Repo().Store().dsn != "loader" {
		t.Fatalf("Loader: %+v", c.notifier)
	}
}

// inTime fails the test when call hangs. It gives what call panicked with, or
// nil.
func inTime(t *testing.T, call func()) any {
	t.Helper()
	ended := make(chan any, 1)
	go func() {
		defer func() { ended <- recover() }()
		call()
	}()
	select {
	case recovered := <-ended:
		return recovered
	case <-time.After(5 * time.Second):
		t.Fatal("it hangs")
		return nil
	}
}

// A factory that asks the container itself isn't found by the check of the
// parameters. Two that asked for each other waited forever, and so did the app
// when it started.
func TestFactoriesThatResolveEachOtherPanic(t *testing.T) {
	const cycle = "dependency cycle: customrouter.cycleA → customrouter.cycleB → customrouter.cycleA"
	for name, testCase := range map[string]struct {
		register func(container *customrouter.Container)
		want     string
	}{
		"two": {func(container *customrouter.Container) {
			container.Register(func() cycleA { customrouter.Resolve[cycleB](container); return nil })
			container.Register(func() cycleB { customrouter.Resolve[cycleA](container); return nil })
		}, cycle},
		"a parameter and Resolve": {func(container *customrouter.Container) {
			container.Register(func(cycleB) cycleA { return nil })
			container.Register(func() cycleB { customrouter.Resolve[cycleA](container); return nil })
		}, cycle},
		"itself": {func(container *customrouter.Container) {
			container.Register(func() cycleA { return customrouter.Resolve[cycleA](container) })
		}, "dependency cycle: customrouter.cycleA → customrouter.cycleA"},
		"further in": {func(container *customrouter.Container) {
			container.Register(func() cycleC { customrouter.Resolve[cycleA](container); return nil })
			container.Register(func() cycleA { customrouter.Resolve[cycleB](container); return nil })
			container.Register(func() cycleB { customrouter.Resolve[cycleA](container); return nil })
		}, cycle},
	} {
		t.Run(name, func(t *testing.T) {
			container := customrouter.NewContainer().Register(func() *store { return &store{dsn: "still works"} })
			testCase.register(container)
			for range 2 { // the second time gives the same message
				recovered := inTime(t, func() {
					if name == "further in" {
						customrouter.Resolve[cycleC](container)
					}
					customrouter.Resolve[cycleA](container)
				})
				if message := fmt.Sprint(recovered); !strings.HasSuffix(message, testCase.want) {
					t.Fatalf("panic %q, want %q", message, testCase.want)
				}
			}
			if recovered := inTime(t, func() { customrouter.Resolve[*store](container) }); recovered != nil {
				t.Fatalf("the rest of the container: %v", recovered)
			}
		})
	}
}

// The same mistake, where each of two requests builds one of them and waits for
// the other's.
func TestFactoriesThatResolveEachOtherInTwoGoroutines(t *testing.T) {
	container := customrouter.NewContainer()
	var both sync.WaitGroup // until both factories are running
	both.Add(2)
	var startedA, startedB sync.Once
	container.Register(func() cycleA {
		startedA.Do(both.Done)
		both.Wait()
		customrouter.Resolve[cycleB](container)
		return nil
	})
	container.Register(func() cycleB {
		startedB.Do(both.Done)
		both.Wait()
		customrouter.Resolve[cycleA](container)
		return nil
	})

	messages := make(chan string, 2)
	resolve := func(call func()) {
		defer func() { messages <- fmt.Sprint(recover()) }()
		call()
	}
	go resolve(func() { customrouter.Resolve[cycleA](container) })
	go resolve(func() { customrouter.Resolve[cycleB](container) })
	for range 2 {
		select {
		case message := <-messages:
			if !strings.Contains(message, "dependency cycle: ") {
				t.Errorf("panic %q", message)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("they hang")
		}
	}
}

// Waiting for what another goroutine is building is not a cycle.
func TestWaitingForAnotherGoroutineIsNotACycle(t *testing.T) {
	container := customrouter.NewContainer()
	building, finish := make(chan struct{}), make(chan struct{})
	var built atomic.Int32
	container.Register(func() *store {
		built.Add(1)
		close(building)
		<-finish
		return &store{dsn: "slow"}
	})
	container.Register(func() repository { return todoRepository{customrouter.Resolve[*store](container)} })

	go customrouter.Resolve[*store](container)
	<-building
	time.AfterFunc(50*time.Millisecond, func() { close(finish) })
	if recovered := inTime(t, func() {
		if dsn := customrouter.Resolve[repository](container).Store().dsn; dsn != "slow" {
			panic("got " + dsn)
		}
	}); recovered != nil || built.Load() != 1 {
		t.Fatalf("%v, built %d times", recovered, built.Load())
	}
}

// A factory that panics leaves its binding free, so the next one gets the real
// error too instead of waiting.
func TestFactoryThatPanicsCanBeTriedAgain(t *testing.T) {
	tries := 0
	container := customrouter.NewContainer().Register(func() *store {
		if tries++; tries == 1 {
			panic("no connection")
		}
		return &store{dsn: "second"}
	})
	if recovered := inTime(t, func() { customrouter.Resolve[*store](container) }); recovered != "no connection" {
		t.Fatalf("panic %v", recovered)
	}
	if recovered := inTime(t, func() { customrouter.Resolve[*store](container) }); recovered != nil {
		t.Fatalf("panic %v", recovered)
	}
}
