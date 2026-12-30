package customrouter

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/customrouter"
	"github.com/nicklasjeppesen/going_internal/super/request"
	"github.com/nicklasjeppesen/going_internal/super/route"
)

// say is a Result that writes the text.
func say(format string, values ...any) Result {
	return func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintf(w, format, values...) }
}

// call sends a request to the router's routes, and gives the status and body.
func call(t *testing.T, router *customrouter.MyRouter, method, address string) (int, string) {
	t.Helper()
	mux := http.NewServeMux()
	router.RegisterRoutes(mux)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(method, address, nil))
	return recorder.Code, recorder.Body.String()
}

// mistakes is what RegisterRoutes panics with, or "".
func mistakes(router *customrouter.MyRouter) (message string) {
	defer func() {
		if recovered := recover(); recovered != nil {
			message = fmt.Sprint(recovered)
		}
	}()
	router.RegisterRoutes(http.NewServeMux())
	return ""
}

func cleanRoutes(t *testing.T) {
	t.Helper()
	route.Reset()
	t.Cleanup(route.Reset)
}

type slug string

// commentController has actions of every kind, right and wrong.
type commentController struct{ customrouter.BaseController }

func (*commentController) Index(request.Requestbase) Result { return say("index") }
func (*commentController) Show(r request.Requestbase) Result {
	return say("%s of %s", r.Param("id"), r.Param("post"))
}
func (*commentController) Destroy(_ request.Requestbase, id int64) Result {
	return say("deleted %d", id)
}
func (*commentController) Update(_ request.Requestbase, post, id int64) Result {
	return say("updated %d of %d", id, post)
}
func (*commentController) BySlug(_ request.Requestbase, name slug) Result {
	return say("slug %s", name)
}
func (*commentController) Pointer(*request.Requestbase) Result { return say("") }
func (*commentController) Price(_ request.Requestbase, price float64) Result {
	return say("")
}
func (*commentController) Text(request.Requestbase) string             { return "text" }
func (*commentController) Three(request.Requestbase) (int, int, error) { return 0, 0, nil }

// An action with one value under a parent got the parent's: DELETE
// /posts/1/comments/9 deleted comment 1.
func TestNestedResourceMustTakeEveryValue(t *testing.T) {
	cleanRoutes(t)
	router := customrouter.NewMyRouter()
	router.Group("/posts/{post}").Resource("/comments", new(commentController)).Only("Destroy", "Update", "Show")

	message := mistakes(router)
	for _, part := range []string{
		"1 mistake(s)", // Update takes both, and Show reads them by name
		"DELETE /posts/{post}/comments/{id}",
		"*customrouter.commentController.Destroy takes 1 value(s) from the path, which has 2: [post id]",
		"it would get {post} first",
		"startup_check_test.go:",
	} {
		if !strings.Contains(message, part) {
			t.Errorf("the message lacks %q:\n%s", part, message)
		}
	}
}

func TestActionsThatTakeEveryValueOrNone(t *testing.T) {
	cleanRoutes(t)
	router := customrouter.NewMyRouter()
	router.Group("/posts/{post}").Resource("/comments", new(commentController)).Except("Destroy")
	router.Get("/tags/{name}", new(commentController), "BySlug")

	for address, want := range map[string]string{
		"GET /posts/1/comments":   "index",
		"GET /posts/1/comments/9": "9 of 1",
		"PUT /posts/1/comments/9": "updated 9 of 1",
		"GET /tags/going":         "slug going",
	} {
		method, path, _ := strings.Cut(address, " ")
		if status, body := call(t, router, method, path); status != http.StatusOK || body != want {
			t.Errorf("%s = %d %q, want %q", address, status, body, want)
		}
	}
}

func TestRoutesThatCannotWork(t *testing.T) {
	controller := new(commentController)
	for name, testCase := range map[string]struct {
		add  func(router *customrouter.MyRouter)
		want string
	}{
		"a value the path doesn't have": {
			func(router *customrouter.MyRouter) { router.Delete("/comments", controller, "Destroy") },
			"takes 1 value(s) from the path, which has 0",
		},
		"the end marker is no value": {
			func(router *customrouter.MyRouter) { router.Get("/{$}", controller, "BySlug") },
			"takes 1 value(s) from the path, which has 0",
		},
		"a pointer to the request": {
			func(router *customrouter.MyRouter) { router.Get("/x", controller, "Pointer") },
			"parameter 1 is a *request.Requestbase",
		},
		"a parameter of another type": {
			func(router *customrouter.MyRouter) { router.Get("/x/{price}", controller, "Price") },
			"parameter 2 is a float64",
		},
		"a string as the answer": {
			func(router *customrouter.MyRouter) { router.Get("/x", controller, "Text") },
			"it returns string, which can't be sent",
		},
		"three return values": {
			func(router *customrouter.MyRouter) { router.Get("/x", controller, "Three") },
			"it returns int and int and error",
		},
		"a controller without the method's name": {
			func(router *customrouter.MyRouter) { router.Get("/x", controller) },
			"*customrouter.commentController isn't a func",
		},
		"no handler": {
			func(router *customrouter.MyRouter) { router.Get("/x", nil) },
			"it has no handler",
		},
		"no raw handler": {
			func(router *customrouter.MyRouter) { router.HandleGet("/x", nil) },
			"it has no handler",
		},
	} {
		t.Run(name, func(t *testing.T) {
			cleanRoutes(t)
			router := customrouter.NewMyRouter()
			testCase.add(router)
			if message := mistakes(router); !strings.Contains(message, testCase.want) {
				t.Errorf("got %q, want it to contain %q", message, testCase.want)
			}
		})
	}
}

// Every mistake is in the one message, and a route that is left out isn't
// checked.
func TestEveryMistakeIsReported(t *testing.T) {
	cleanRoutes(t)
	router := customrouter.NewMyRouter()
	router.Get("/a", new(commentController), "Text")
	router.Get("/b", http.NotFound)
	router.Get("/c", new(commentController), "Pointer")
	router.Group("/posts/{post}").Resource("/comments", new(commentController)).Only("Index")

	message := mistakes(router)
	if !strings.Contains(message, "2 mistake(s)") || !strings.Contains(message, "GET /a") || !strings.Contains(message, "GET /c") {
		t.Fatalf("got:\n%s", message)
	}
}

// lockedController lets nobody through to the actions its hook names.
type lockedController struct {
	customrouter.BaseController
	only, except []string
}

func (c *lockedController) Loader() {
	hook := c.AddBeforeAction(func(r request.Requestbase) bool {
		http.Error(r.W, "locked", http.StatusForbidden)
		return false
	})
	if c.only != nil {
		hook.Only(c.only...)
	}
	if c.except != nil {
		hook.Except(c.except...)
	}
}

func (*lockedController) Index(request.Requestbase) Result { return say("index") }
func (*lockedController) Destroy(_ request.Requestbase, id int64) Result {
	return say("deleted %d", id)
}

// Only("Destory") never ran, so everyone could delete.
func TestHookWithUnknownAction(t *testing.T) {
	for name, controller := range map[string]*lockedController{
		"Only":   {only: []string{"Destory"}},
		"Except": {except: []string{"Destory"}},
	} {
		cleanRoutes(t)
		router := customrouter.NewMyRouter()
		router.Delete("/posts/{id}", controller, "Destroy")
		want := `*customrouter.lockedController has no action "Destory", which its BeforeAction has in ` + name
		if message := mistakes(router); !strings.Contains(message, want) {
			t.Errorf("%s: got %q, want it to contain %q", name, message, want)
		}
	}

	cleanRoutes(t)
	router := customrouter.NewMyRouter()
	router.Delete("/posts/{id}", &lockedController{only: []string{"destroy"}}, "Destroy")
	if status, body := call(t, router, "DELETE", "/posts/4"); status != http.StatusForbidden {
		t.Errorf("a hook for destroy, in lower case: %d %q, want 403", status, body)
	}
}

// valueController has only value receivers, so it could be given by value; its
// hooks were lost then.
type valueController struct {
	customrouter.BaseController
	greeting string
}

func (c valueController) Loader() valueController {
	c.AddBeforeAction(func(r request.Requestbase) bool {
		if r.R.Header.Get("Authorization") == "" {
			http.Error(r.W, "log in first", http.StatusUnauthorized)
			return false
		}
		return true
	})
	return c
}

func (c valueController) Index(request.Requestbase) Result { return say("%s", c.greeting) }

func TestControllerGivenByValueKeepsItsHooks(t *testing.T) {
	for name, controller := range map[string]any{
		"a value":                        valueController{greeting: "hej"},
		"a pointer":                      &valueController{greeting: "hej"},
		"a value with pointer receivers": lockedController{},
	} {
		cleanRoutes(t)
		router := customrouter.NewMyRouter()
		router.Get("/x", controller, "Index")
		router.Resource("/posts", controller).Only("Index")
		for _, address := range []string{"/x", "/posts"} {
			if status, body := call(t, router, "GET", address); status != http.StatusUnauthorized && status != http.StatusForbidden {
				t.Errorf("%s, %s: %d %q, the hook didn't run", name, address, status, body)
			}
		}
	}

	cleanRoutes(t)
	router := customrouter.NewMyRouter()
	router.Get("/x", valueController{greeting: "hej"}, "Index")
	mux := http.NewServeMux()
	router.RegisterRoutes(mux)
	for range 2 {
		request := httptest.NewRequest("GET", "/x", nil)
		request.Header.Set("Authorization", "yes")
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, request)
		if recorder.Body.String() != "hej" {
			t.Errorf("logged in: %d %q", recorder.Code, recorder.Body.String())
		}
	}
}
