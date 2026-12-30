package customrouter

import (
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/customrouter"
	"github.com/nicklasjeppesen/going_internal/super/middleware"
	"github.com/nicklasjeppesen/going_internal/super/request"
)

type storeController struct{ store *store }

func (controller *storeController) Loader(store *store) { controller.store = store }

func (controller *storeController) Show(request.Requestbase) Result {
	return say("%s", controller.store.dsn)
}

// A test may put a fake in the container after the app has added its routes: the
// next request gets it.
func TestDependencyRegisteredAgainAfterTheRoutes(t *testing.T) {
	container := customrouter.NewContainer().Register(func() *store { return &store{dsn: "real"} })
	router := customrouter.NewMyRouter().UseContainer(container)
	router.Get("/store", new(storeController), "Show")
	if _, body := call(t, router, http.MethodGet, "/store"); body != "real" {
		t.Fatalf("got %q", body)
	}
	container.Register(func() *store { return &store{dsn: "fake"} })
	if _, body := call(t, router, http.MethodGet, "/store"); body != "fake" {
		t.Errorf("got %q after the store was registered again, want the new one", body)
	}
}

// The same when it is registered again while the first one is being built.
func TestDependencyRegisteredAgainWhileItIsBuilt(t *testing.T) {
	container := customrouter.NewContainer()
	container.Register(func() *store {
		container.Register(func() *store { return &store{dsn: "second"} })
		return &store{dsn: "first"}
	})
	customrouter.Resolve[*store](container)
	if got := customrouter.Resolve[*store](container).dsn; got != "second" {
		t.Errorf("got the %s store, want the one registered last", got)
	}
}

// choosyController's Loader answers with another controller for some requests.
type choosyController struct{ chosen *string }

type danishController struct{ name string }
type englishController struct {
	first int // so the methods of the two are not in the same place
	name  string
}

func (controller *choosyController) Loader() any {
	switch *controller.chosen {
	case "da":
		return &danishController{"verden"}
	case "en":
		return englishController{name: "world"} // by value, see asPointer
	}
	return struct{}{}
}

func (controller *danishController) Show(request.Requestbase) Result {
	return say("hej %s", controller.name)
}
func (*englishController) About(request.Requestbase) Result { return say("about") }
func (controller *englishController) Show(request.Requestbase) Result {
	return say("hello %s", controller.name)
}

func TestLoaderThatReturnsAnotherController(t *testing.T) {
	chosen := "da"
	router := customrouter.NewMyRouter()
	router.Get("/", &choosyController{&chosen}, "Show")
	for _, testCase := range []struct{ language, want string }{{"da", "hej verden"}, {"en", "hello world"}, {"da", "hej verden"}} {
		chosen = testCase.language
		if _, body := call(t, router, http.MethodGet, "/"); body != testCase.want {
			t.Errorf("%s: got %q, want %q", testCase.language, body, testCase.want)
		}
	}
	chosen = "neither"
	wantPanic(t, func() { call(t, router, http.MethodGet, "/") }, `method "Show" not found`)
}

type orderForm struct {
	Customer string   `form:"customer"`
	Tags     []string `form:"tags"`
	Rows     []struct {
		Price int `form:"price"`
	} `form:"rows"`
}

type noteForm struct {
	Text string   `form:"text"`
	Tags []string `form:"tags"`
}

// The forms are read by one decoder. What one request sent must never be seen in
// another.
func TestFormsAreNotMixed(t *testing.T) {
	router := customrouter.NewMyRouter()
	router.Post("/orders", func(r request.RequestBodybase[orderForm]) Result { return say("%+v", r.Body) })
	router.Post("/notes", func(r request.RequestBodybase[*noteForm]) Result { return say("%+v", *r.Body) })
	mux := http.NewServeMux()
	router.RegisterRoutes(mux)

	var requests sync.WaitGroup
	for number := range 200 {
		for _, sent := range []struct{ address, body, want string }{
			{"/orders", fmt.Sprintf("customer=c%d&tags=a%d&tags=b&rows[0].price=%d&rows[1].price=7", number, number, number), fmt.Sprintf("{Customer:c%d Tags:[a%d b] Rows:[{Price:%d} {Price:7}]}", number, number, number)},
			{"/orders", "customer=empty", "{Customer:empty Tags:[] Rows:[]}"},
			{"/orders", "rows[0].price=3", "{Customer: Tags:[] Rows:[{Price:3}]}"},
			{"/notes", fmt.Sprintf("text=t%d&tags[0]=x", number), fmt.Sprintf("{Text:t%d Tags:[x]}", number)},
			{"/notes", "text=", "{Text: Tags:[]}"},
		} {
			requests.Go(func() {
				if body := post(mux, sent.address, "application/x-www-form-urlencoded", sent.body); body != sent.want {
					t.Errorf("%s %s: got %q, want %q", sent.address, sent.body, body, sent.want)
				}
			})
		}
	}
	requests.Wait()
}

// JSON that isn't an object can be read too. It gave a panic, and so a 500.
func TestBodyThatIsNotAStruct(t *testing.T) {
	router := customrouter.NewMyRouter()
	router.Post("/list", func(r request.RequestBodybase[[]int]) Result { return say("%v", r.Body) })
	router.Post("/map", func(r request.RequestBodybase[map[string]int]) Result { return say("%v", r.Body) })
	mux := http.NewServeMux()
	router.RegisterRoutes(mux)
	if body := post(mux, "/list", "application/json", "[1,2,3]"); body != "[1 2 3]" {
		t.Errorf("list: %q", body)
	}
	if body := post(mux, "/map", "application/json", `{"a":1}`); body != "map[a:1]" {
		t.Errorf("map: %q", body)
	}
}

// The older names do the same as Middleware, and the order is that of the calls.
func TestThreeWaysToAddMiddleware(t *testing.T) {
	router := customrouter.NewMyRouter()
	router.
		AddmiddlewareGroup(middleware.MiddlewareGroup{trail("1"), trail("2")}).
		Addmiddleware(trail("3")).
		Middleware(trail("4"), trail("5")).
		Middleware(middleware.MiddlewareGroup{trail("6"), trail("7")}...)
	router.HandleGet("/", done)
	if _, body := call(t, router, http.MethodGet, "/"); body != "1>2>3>4>5>6>7>done" {
		t.Errorf("got %q", body)
	}
}
