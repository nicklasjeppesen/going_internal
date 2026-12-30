package customrouter_test

import (
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nicklasjeppesen/going_internal/super/customrouter"
	"github.com/nicklasjeppesen/going_internal/super/internal/routelist"
	"github.com/nicklasjeppesen/going_internal/super/middleware"
	"github.com/nicklasjeppesen/going_internal/super/request"
	"github.com/nicklasjeppesen/going_internal/super/socket"
)

func listedFirst(next request.Handler) request.Handler  { return next }
func listedSecond(next request.Handler) request.Handler { return next }
func listedOwn(next request.Handler) request.Handler    { return next }

// listedVariable is a middleware whose name Go doesn't keep.
var listedVariable = func(next request.Handler) request.Handler { return next }

type listedGuard struct{}

func (guard *listedGuard) Check(next request.Handler) request.Handler { return next }

func listedMade[Value any](Value) middleware.Middleware {
	return func(next request.Handler) request.Handler { return next }
}

type listedController struct{}

func (controller *listedController) Index() http.HandlerFunc                  { return nil }
func (controller *listedController) Show(id string) http.HandlerFunc          { return nil }
func (controller *listedController) Plain(http.ResponseWriter, *http.Request) {}

func listedFunction(http.ResponseWriter, *http.Request) {}

type listedHub struct{ socket.BaseHub }

func (hub *listedHub) RegisterRoutes()                 {}
func (hub *listedHub) CancelConnection(*socket.Client) {}

// listed are the routes the router writes when it registers them.
func listed(t *testing.T, register ...func(*http.ServeMux)) []routelist.Route {
	t.Helper()
	file := filepath.Join(t.TempDir(), "routes.json")
	t.Setenv(routelist.Variable, file)
	mux := http.NewServeMux()
	for _, registerRoutes := range register {
		registerRoutes(mux)
	}
	routes, err := routelist.Read(file)
	if err != nil {
		t.Fatal(err)
	}
	return routes
}

// The middlewares are in the order a request goes through them, also when they
// are added after the routes.
func TestListedRoutesHaveTheirMiddleware(t *testing.T) {
	router := customrouter.NewMyRouter()
	router.Get("/listed", new(listedController), "Index").Name("listed.index")
	group := router.Group("/listed-admin")
	group.Get("/{id}", new(listedController), "Show").AddMiddleware(listedOwn, listedFirst)
	group.Middleware(listedSecond)
	router.Middleware(listedFirst)

	want := []routelist.Route{
		{Method: "GET", Path: "/listed", Name: "listed.index", Action: "customrouter_test.listedController.Index",
			Shared: []string{"listedFirst"}, Own: []string{}},
		{Method: "GET", Path: "/listed-admin/{id}", Action: "customrouter_test.listedController.Show",
			Shared: []string{"listedFirst", "listedSecond"}, Own: []string{"listedOwn", "listedFirst"}},
	}
	if got := listed(t, router.RegisterRoutes); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestListedMiddlewareNames(t *testing.T) {
	limit := middleware.RateLimit(1, time.Minute, middleware.ByIP)
	inside := func(next request.Handler) request.Handler { return next }
	for want, used := range map[string]middleware.Middleware{
		"listedFirst":                  listedFirst,
		"CsrfMiddleware":               middleware.CsrfMiddleware,
		"RateLimit(…)":                 limit,
		"listedMade(…)":                listedMade(1),
		"listedGuard.Check":            new(listedGuard).Check,
		"TestListedMiddlewareNames(…)": inside,
		"func at list_test.go:23":      listedVariable,
	} {
		router := customrouter.NewMyRouter()
		router.Get("/listed-middleware", listedFunction).AddMiddleware(used)
		if got := listed(t, router.RegisterRoutes)[0].Own; !reflect.DeepEqual(got, []string{want}) {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestListedActions(t *testing.T) {
	controller := new(listedController)
	for want, add := range map[string]func(*customrouter.MyRouter){
		"customrouter_test.listedController.Show":  func(router *customrouter.MyRouter) { router.Get("/listed/{id}", controller, "Show") },
		"customrouter_test.listedController.Plain": func(router *customrouter.MyRouter) { router.Get("/listed", controller.Plain) },
		"customrouter_test.listedFunction":         func(router *customrouter.MyRouter) { router.Get("/listed", listedFunction) },
		"http.NotFound":                            func(router *customrouter.MyRouter) { router.Get("/listed", http.NotFound) },
		"func in customrouter_test.TestListedActions": func(router *customrouter.MyRouter) {
			router.HandleGet("/listed", func(*request.Requestbase) {})
		},
	} {
		router := customrouter.NewMyRouter()
		add(router)
		if got := listed(t, router.RegisterRoutes)[0].Action; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// An app has several routers, and each writes its routes after the others'. Only
// the routes that are registered are written.
func TestListedRoutesOfEveryRouter(t *testing.T) {
	web, empty, api := customrouter.NewMyRouter(), customrouter.NewMyRouter(), customrouter.NewMyRouter()
	web.Resource("/listed-posts", new(listedController)).Except(customrouter.ActionShow)
	api.Post("/listed-api", listedFunction)
	sockets := socket.NewSocketRouter()
	sockets.MapHub("/listed-ws", new(listedHub), listedFirst)

	var got []string
	for _, route := range listed(t, web.RegisterRoutes, empty.RegisterRoutes, api.RegisterRoutes, sockets.RegisterRoutes) {
		got = append(got, route.Method+" "+route.Path+" "+strings.Join(route.Own, ","))
	}
	if want := []string{"GET /listed-posts ", "POST /listed-api ", "GET /listed-ws listedFirst"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The app itself never writes a list.
func TestRoutesAreNotListedByTheApp(t *testing.T) {
	folder := t.TempDir()
	t.Chdir(folder)
	t.Setenv(routelist.Variable, "")
	router := customrouter.NewMyRouter()
	router.Get("/listed", listedFunction)
	router.RegisterRoutes(http.NewServeMux())
	if files, _ := filepath.Glob(filepath.Join(folder, "*")); len(files) > 0 {
		t.Errorf("wrote %v", files)
	}
}
