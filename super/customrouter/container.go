package customrouter

import (
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"sync"
)

// ---- Dependency injection container ----

// binding is one entry in the container: a factory, called lazily on first
// resolve, and the value it returned, cached from then on (singleton). The
// container's lock guards it.
type binding struct {
	bound   reflect.Type
	factory reflect.Value

	builder  string // the goroutine that runs the factory now, or ""
	done     bool
	instance reflect.Value
}

// Container is a minimal DI container that maps a type (normally an
// interface) to a factory function that produces it. It resolves the
// parameters of a controller's Loader(...) method, the parameters of other
// factories, and (through events.WithResolver) those of event listener
// factories.
//
// It is safe for concurrent use: controllers call Loader per request, so
// Resolve runs from many goroutines at once.
type Container struct {
	// ready has the values that are built, for Resolve to find without the lock:
	// every request asks for those of its controller's Loader. It is only changed
	// with the lock held.
	ready sync.Map // reflect.Type → reflect.Value

	mu       sync.Mutex // guards everything below; never held while a factory runs
	bindings map[reflect.Type]*binding

	// While factories run: what each goroutine is building, outermost first, and
	// what it waits for another one to build. finished tells the waiting ones to
	// look again.
	building map[string][]*binding
	waiting  map[string]*binding
	finished *sync.Cond
}

// NewContainer creates an empty DI container.
func NewContainer() *Container {
	container := &Container{
		bindings: map[reflect.Type]*binding{},
		building: map[string][]*binding{},
		waiting:  map[string]*binding{},
	}
	container.finished = sync.NewCond(&container.mu)
	return container
}

// Register binds a type to a factory function. The type is the factory's
// return type. The factory may take parameters: each is resolved from the
// container by its type, like a Loader's. The dependency is built lazily — the
// first time it's resolved — and then cached (singleton). Registering the same
// type again replaces its binding.
//
// Example:
//
//	container.Register(func() *service.Store { return service.Default() })
//	container.Register(func(store *service.Store) todo.Repository {
//		return infrastructure.NewTodoRepository(store)
//	})
func (c *Container) Register(factory interface{}) *Container {
	factoryType := reflect.TypeOf(factory)
	if factoryType == nil || factoryType.Kind() != reflect.Func {
		panic("customrouter: Register expects a func, e.g. func() helper.ILogger { ... }")
	}
	if factoryType.NumOut() != 1 || factoryType.IsVariadic() {
		panic(fmt.Sprintf("customrouter: the factory passed to Register must return exactly one value and not be variadic, e.g. func(store *Store) helper.ILogger; got %s", factoryType))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bindings[factoryType.Out(0)] = &binding{bound: factoryType.Out(0), factory: reflect.ValueOf(factory)}
	c.ready.Delete(factoryType.Out(0)) // the value of the binding it replaces
	return c
}

// Resolve returns the value bound to t, building it (and what its factory
// needs) the first time. It is false when nothing is registered for t.
//
// It panics when a factory needs a type that isn't registered, or when the
// factories need each other in a cycle, as parameters or by calling Resolve; both
// are wiring mistakes, found the first time the binding is resolved (normally at
// startup).
func (c *Container) Resolve(t reflect.Type) (reflect.Value, bool) {
	if instance, built := c.ready.Load(t); built {
		return instance.(reflect.Value), true
	}
	b := c.lookup(t)
	if b == nil {
		return reflect.Value{}, false
	}
	if err := c.check(t, nil); err != nil {
		panic(err)
	}
	return c.build(b), true
}

// Resolve returns the value of type T from the container. It panics when
// nothing is registered for T (see Container.Resolve for the other panics).
//
//	todos := customrouter.Resolve[todo.Repository](container)
func Resolve[T any](c *Container) T {
	t := reflect.TypeFor[T]()
	value, ok := c.Resolve(t)
	if !ok {
		panic(fmt.Sprintf("customrouter: nothing is registered for %s", t))
	}
	out, _ := value.Interface().(T) // a nil interface value stays T's zero value
	return out
}

// lookup is the binding of t, or nil.
func (c *Container) lookup(t reflect.Type) *binding {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bindings[t]
}

// built reports whether the binding's factory has run.
func (c *Container) built(b *binding) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return b.done
}

// check walks the factory parameters of t without calling anything, and
// reports a parameter type that isn't registered or a cycle. chain is the
// path of types that led to t.
func (c *Container) check(t reflect.Type, chain []reflect.Type) error {
	for i, seen := range chain {
		if seen == t {
			return cycleError(append(append([]reflect.Type{}, chain[i:]...), t))
		}
	}
	b := c.lookup(t)
	if c.built(b) {
		return nil
	}

	chain = append(chain[:len(chain):len(chain)], t)
	factoryType := b.factory.Type()
	for i := 0; i < factoryType.NumIn(); i++ {
		param := factoryType.In(i)
		if c.lookup(param) == nil {
			return fmt.Errorf("customrouter: the factory for %s needs %s (param %d), which is not registered (chain: %s)",
				t, param, i, chainString(append(chain[:len(chain):len(chain)], param)))
		}
		if err := c.check(param, chain); err != nil {
			return err
		}
	}
	return nil
}

// build calls b's factory with its resolved parameters, once. While another
// goroutine does, it waits.
//
// A factory may call Resolve itself, which check can't see. So build panics when
// b can only be finished after what this goroutine is building: it would wait
// forever.
func (c *Container) build(b *binding) reflect.Value {
	goroutine := currentGoroutine()

	c.mu.Lock()
	for !b.done && b.builder != "" {
		if chain := c.cycle(goroutine, b); chain != nil {
			c.mu.Unlock()
			panic(cycleError(chain))
		}
		c.waiting[goroutine] = b
		c.finished.Wait()
		delete(c.waiting, goroutine)
	}
	if b.done {
		defer c.mu.Unlock()
		return b.instance
	}
	b.builder = goroutine
	c.building[goroutine] = append(c.building[goroutine], b)
	c.mu.Unlock()

	var instance reflect.Value
	returned := false
	defer func() { // also when the factory panics: the next one may try again
		c.mu.Lock()
		defer c.mu.Unlock()
		b.instance, b.done, b.builder = instance, returned, ""
		if returned && c.bindings[b.bound] == b { // not replaced in the meantime
			c.ready.Store(b.bound, instance)
		}
		if outer := c.building[goroutine]; len(outer) > 1 {
			c.building[goroutine] = outer[:len(outer)-1]
		} else {
			delete(c.building, goroutine)
		}
		c.finished.Broadcast()
	}()

	factoryType := b.factory.Type()
	args := make([]reflect.Value, factoryType.NumIn())
	for i := range args {
		param := factoryType.In(i)
		dep := c.lookup(param)
		if dep == nil {
			panic(fmt.Sprintf("customrouter: the factory for %s needs %s (param %d), which is not registered", b.bound, param, i))
		}
		args[i] = c.build(dep)
	}
	instance = b.factory.Call(args)[0]
	returned = true
	return instance
}

// cycle is the chain of types from wanted back to itself, when the goroutine
// that builds wanted is this one, or waits (perhaps through others) for something
// this one builds. Otherwise it is nil, and wanted will be finished. The caller
// has the lock.
func (c *Container) cycle(goroutine string, wanted *binding) []reflect.Type {
	var chain []reflect.Type
	for needed := wanted; needed != nil && needed.builder != ""; {
		builder := needed.builder
		found := false
		for _, b := range c.building[builder] {
			if found = found || b == needed; found {
				chain = append(chain, b.bound)
			}
		}
		if builder == goroutine {
			return append(chain, wanted.bound)
		}
		needed = c.waiting[builder]
	}
	return nil
}

// currentGoroutine is the number of the goroutine that calls it, from the first
// line of its stack trace: "goroutine 18 [running]:". Go has no other way to ask
// whether two calls come from the same one.
func currentGoroutine() string {
	trace := make([]byte, 64)
	trace = trace[:runtime.Stack(trace, false)]
	return strings.Fields(string(trace))[1]
}

func cycleError(chain []reflect.Type) error {
	return fmt.Errorf("customrouter: dependency cycle: %s", chainString(chain))
}

// chainString is "A → B → A".
func chainString(chain []reflect.Type) string {
	names := make([]string, len(chain))
	for i, t := range chain {
		names[i] = t.String()
	}
	return strings.Join(names, " → ")
}
