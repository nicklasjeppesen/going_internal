package customrouter

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/customrouter"
	"github.com/nicklasjeppesen/going_internal/super/middleware"
	"github.com/nicklasjeppesen/going_internal/super/request"
	"github.com/nicklasjeppesen/going_internal/super/route"
)

// trail is a middleware that writes its name before the answer.
func trail(name string) middleware.Middleware {
	return func(next request.Handler) request.Handler {
		return func(r *request.Requestbase) {
			r.W.Write([]byte(name + ">"))
			next(r)
		}
	}
}

func done(r *request.Requestbase) { r.W.Write([]byte("done")) }

// A group's middleware was only for the routes added after it, so a route above
// admin.Middleware(auth) was open to everyone.
func TestGroupMiddlewareIsForEveryRoute(t *testing.T) {
	router := customrouter.NewMyRouter()
	admin := router.Group("/admin")
	admin.HandleGet("/before", done)
	users := admin.Group("/users")
	users.HandleGet("/before", done).AddMiddleware(trail("route"))
	admin.Middleware(trail("admin"))
	users.Middleware(trail("users"))
	admin.HandleGet("/after", done)
	router.HandleGet("/open", done)
	router.Addmiddleware(trail("root"))

	for address, want := range map[string]string{
		"/admin/before":       "root>admin>done",
		"/admin/after":        "root>admin>done",
		"/admin/users/before": "root>admin>users>route>done",
		"/open":               "root>done",
	} {
		if _, body := call(t, router, "GET", address); body != want {
			t.Errorf("%s = %q, want %q", address, body, want)
		}
	}
}

// Except after Only turned every other action on again, Destroy too.
func TestResourceOnlyAndExceptTogether(t *testing.T) {
	for name, testCase := range map[string]struct {
		limit func(resource *customrouter.Resource)
		want  []string
	}{
		"Only then Except": {
			func(resource *customrouter.Resource) { resource.Only("Index", "Show").Except("Show") },
			[]string{"GET /posts"},
		},
		"Except then Only": {
			func(resource *customrouter.Resource) { resource.Except("Show").Only("Index", "Show") },
			[]string{"GET /posts"},
		},
		"Except twice": {
			func(resource *customrouter.Resource) { resource.Except("Destroy").Except("Update", "Show") },
			[]string{"GET /posts"},
		},
		"Only twice": {
			func(resource *customrouter.Resource) { resource.Only("Index").Only("destroy") },
			[]string{"DELETE /posts/{id}"},
		},
		"Only nothing": {
			func(resource *customrouter.Resource) { resource.Only() },
			[]string{},
		},
	} {
		cleanRoutes(t)
		router := customrouter.NewMyRouter()
		testCase.limit(router.Resource("/posts", new(commentController)))
		got := []string{}
		for _, info := range router.Routes() {
			got = append(got, info.Method+" "+info.Path)
		}
		if !reflect.DeepEqual(got, testCase.want) {
			t.Errorf("%s: %v, want %v", name, got, testCase.want)
		}
	}
}

func TestResourceUnknownAction(t *testing.T) {
	for name, limit := range map[string]func(resource *customrouter.Resource){
		"Only":   func(resource *customrouter.Resource) { resource.Only("Indx") },
		"Except": func(resource *customrouter.Resource) { resource.Except("Destory") },
	} {
		func() {
			defer func() {
				if message, _ := recover().(string); !strings.Contains(message, "."+name+": unknown action") {
					t.Errorf("%s: want a panic, got %q", name, message)
				}
			}()
			cleanRoutes(t)
			limit(customrouter.NewMyRouter().Resource("/posts", new(commentController)))
		}()
	}
}

// Addprefix did nothing for the routes that were already there, which is where
// the docs use it. Names follow, also on a router that is built again.
func TestAddprefixAfterTheRoutes(t *testing.T) {
	cleanRoutes(t)
	build := func() *customrouter.MyRouter {
		router := customrouter.NewMyRouter()
		router.HandleGet("/users", done).Name("users")
		api := router.Group("/api")
		api.HandleGet("/ping", done).Name("ping")
		posts := api.Resource("/posts", new(commentController)).Only("Index", "Show").Name("posts")
		router.Addprefix("/sample")
		posts.Param("post") // still changes the routes, with the prefix
		api.HandleGet("/later", done).Name("later")
		return router
	}
	build()
	router := build()

	want := []string{"/sample/api/later", "/sample/api/ping", "/sample/api/posts", "/sample/api/posts/{post}", "/sample/users"}
	var got []string
	for _, info := range router.Routes() {
		got = append(got, info.Path)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("paths %v, want %v", got, want)
	}
	for name, want := range map[string]string{
		"users": "/sample/users", "ping": "/sample/api/ping", "posts.index": "/sample/api/posts", "later": "/sample/api/later",
	} {
		if address, err := route.URL(name); err != nil || address != want {
			t.Errorf("route.URL(%q) = %q %v, want %q", name, address, err, want)
		}
	}
	if status, _ := call(t, router, "GET", "/sample/users"); status != http.StatusOK {
		t.Errorf("/sample/users: %d", status)
	}
	if status, _ := call(t, router, "GET", "/users"); status != http.StatusNotFound {
		t.Errorf("/users: %d, want 404", status)
	}
}

// A group's prefix changes only its own routes, and goes before the whole path,
// as before.
func TestAddprefixOnAGroup(t *testing.T) {
	router := customrouter.NewMyRouter()
	api := router.Group("/api")
	api.HandleGet("/one", done)
	router.HandleGet("/open", done)
	api.Addprefix("/v1")
	api.HandleGet("/two", done)
	for address, want := range map[string]int{"/v1/api/one": 200, "/v1/api/two": 200, "/open": 200, "/api/one": 404} {
		if status, _ := call(t, router, "GET", address); status != want {
			t.Errorf("%s: %d, want %d", address, status, want)
		}
	}
}

// Two routes in different routers can still not have the same name, when the
// prefixes come afterwards.
func TestAddprefixKeepsNamesUnique(t *testing.T) {
	cleanRoutes(t)
	first, second := customrouter.NewMyRouter(), customrouter.NewMyRouter()
	first.HandleGet("/users", done).Name("users")
	second.HandleGet("/users", done).Name("users")
	first.Addprefix("/a")
	second.Addprefix("/b")
	if message := mistakes(first) + mistakes(second); !strings.Contains(message, `the name "users" is used by two routes`) {
		t.Fatalf("got %q", message)
	}
}

// Group("api") was taken for a host name, so its routes were never found.
func TestPrefixWithoutASlash(t *testing.T) {
	router := customrouter.NewMyRouter()
	router.Group("api").HandleGet("/a", done)
	router.Group("/api").Group("v1.0").HandleGet("/b", done)
	router.Group("").Group("{team}").HandleGet("/c", done)
	router.Group("api.example.com").HandleGet("/d", done)
	for address, want := range map[string]int{
		"/api/a": 200, "/api/v1.0/b": 200, "/red/c": 200, "http://api.example.com/d": 200, "/d": 404,
	} {
		if status, _ := call(t, router, "GET", address); status != want {
			t.Errorf("%s: %d, want %d", address, status, want)
		}
	}

	prefixed := customrouter.NewMyRouter()
	prefixed.HandleGet("/users", done)
	prefixed.Addprefix("sample")
	if status, _ := call(t, prefixed, "GET", "/sample/users"); status != http.StatusOK {
		t.Errorf("Addprefix without a slash: %d", status)
	}
}
