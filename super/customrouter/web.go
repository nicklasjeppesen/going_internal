// Package customrouter implements a custom HTTP router that wraps around net/http.ServeMux.
// It supports route grouping, automatic extraction of path parameters, named routes,
// and middleware chaining at both route and router levels.
package customrouter

import (
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	middlewarestdlib "github.com/nicklasjeppesen/going_internal/super/middleware"
	"github.com/nicklasjeppesen/going_internal/super/request"
	"github.com/nicklasjeppesen/going_internal/super/route"
)

// Modifier defines a function signature that processes an HTTP response and request.
//type Modifier func(w http.ResponseWriter, r *http.Request)

type Modifier = request.Handler

// NewMyRouter creates and initializes a new instance of MyRouter.
func NewMyRouter() *MyRouter {
	return &MyRouter{}
}

// MyRouter manages a collection of routes, global middlewares, and an optional URL prefix.
//
// A MyRouter can either be the "root" router (root == nil), which owns the actual
// Handlers slice that gets registered on the http.ServeMux, or a "group" router
// created via Group(), which shares the root's Handlers slice but carries its own
// prefix and middleware chain.
type MyRouter struct {
	// Handlers is the list of registered routes. Only populated/used on the root router.
	Handlers []Route

	// middlewares holds the middlewares of every route registered through this
	// router (or a group derived from it).
	middlewares []middlewarestdlib.Middleware

	// prefix is prepended to every URL path registered through this router. A
	// group's starts with its parent's.
	prefix string

	// parent is the router this group was made from with Group. nil if this is
	// the root.
	parent *MyRouter

	// groups are the groups made from this router.
	groups []*MyRouter

	// container is the DI container used to resolve controller Loader() dependencies.
	// Only meaningful on the root router.
	container *Container
}

// UseContainer wires a DI container into the router. Any controller passed to
// Get/Post/etc. that defines a Loader(...) method will have its dependencies
// resolved from this container.
func (router *MyRouter) UseContainer(container *Container) *MyRouter {
	router.rootRouter().container = container
	return router
}

// rootRouter returns the top-level router that owns the Handlers slice.
func (router *MyRouter) rootRouter() *MyRouter {
	for router.parent != nil {
		router = router.parent
	}
	return router
}

// Group creates a sub-router scoped under the given path prefix.
//
// Example:
//
//	adminRouter := webrouter.Group("/admin").Middleware(someMiddleware)
//	adminRouter.Get("/dashboard", homeController, "Home").Name("admin.dashboard")
//
// Routes registered on the returned router are still stored on the top-level
// router (so a single RegisterRoutes call picks them all up), but automatically
// inherit the combined prefix and middlewares of every Group() in the chain.
//
// A prefix without a slash in front gets one: Group("admin") is Group("/admin").
// Only on a router without a prefix, a first part with a dot is a host name, as
// in the patterns of net/http: Group("api.example.com").
func (router *MyRouter) Group(prefix string) *MyRouter {
	if router.prefix == "" {
		prefix = withSlash(prefix)
	} else if prefix != "" && !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	group := &MyRouter{prefix: router.prefix + prefix, parent: router}
	router.groups = append(router.groups, group)
	return group
}

// withSlash puts a slash in front of a prefix without one, unless it starts with
// a host name (something with a dot).
func withSlash(prefix string) string {
	first, _, _ := strings.Cut(prefix, "/")
	if first == "" || strings.Contains(first, ".") {
		return prefix
	}
	return "/" + prefix
}

// allMiddlewares are the middlewares a route registered through this router
// runs through, outermost first: the root router's, then those of each group on
// the way to this one.
func (router *MyRouter) allMiddlewares() middlewarestdlib.MiddlewareGroup {
	if router.parent == nil {
		return router.middlewares
	}
	return append(append(middlewarestdlib.MiddlewareGroup{}, router.parent.allMiddlewares()...), router.middlewares...)
}

// Middleware appends one or more middlewares to this router/group. Every route
// of it (and of the groups derived from it) passes through these middlewares, no
// matter whether it was registered before or after. Returns itself to allow
// chaining, e.g.:
//
//	adminRouter := webrouter.Group("/admin").Middleware(authMiddleware)
func (router *MyRouter) Middleware(middlewares ...middlewarestdlib.Middleware) *MyRouter {
	router.middlewares = append(router.middlewares, middlewares...)
	return router
}

// ---- New API: Get/Post/etc. that also accept a controller + method name ----

// Get registers a GET route. handlerOrController is either:
//   - a handler function / bound method: Get("/dashboard", homeController.Home)
//   - a controller instance, paired with a method name string:
//     Get("/dashboard", homeController, "Home")
//
// When a controller + method name is used, and the controller defines a
// Loader(...) method, its dependencies are resolved from the router's
// Container (see UseContainer), and any BeforeAction/AfterAction hooks on the
// resolved controller are wired in automatically.
func (router *MyRouter) Get(path string, handlerOrController interface{}, methodName ...string) *Route {
	return router.dispatch("GET", path, handlerOrController, methodName...)
}

func (router *MyRouter) Post(path string, handlerOrController interface{}, methodName ...string) *Route {
	return router.dispatch("POST", path, handlerOrController, methodName...)
}

func (router *MyRouter) Put(path string, handlerOrController interface{}, methodName ...string) *Route {
	return router.dispatch("PUT", path, handlerOrController, methodName...)
}

func (router *MyRouter) Delete(path string, handlerOrController interface{}, methodName ...string) *Route {
	return router.dispatch("DELETE", path, handlerOrController, methodName...)
}

func (router *MyRouter) Patch(path string, handlerOrController interface{}, methodName ...string) *Route {
	return router.dispatch("PATCH", path, handlerOrController, methodName...)
}

func (router *MyRouter) Options(path string, handlerOrController interface{}, methodName ...string) *Route {
	return router.dispatch("OPTIONS", path, handlerOrController, methodName...)
}

// Query registers a QUERY route. QUERY is a safe, idempotent method like GET,
// but unlike GET it may carry a request body, which makes it suitable for
// complex searches that do not fit in a URL.
func (router *MyRouter) Query(path string, handlerOrController interface{}, methodName ...string) *Route {
	return router.dispatch("QUERY", path, handlerOrController, methodName...)
}

// dispatch builds the right Modifier (plain handler vs. resolved controller
// action with DI + before/after hooks) and registers it as a Route.
func (router *MyRouter) dispatch(httpType, path string, handlerOrController interface{}, methodName ...string) *Route {
	if len(methodName) > 0 {
		modifier, called := buildControllerAction(router.rootRouter().container, handlerOrController, methodName[0])
		return router.add(Route{path: path, httpType: httpType, handler: modifier, action: called})
	}
	return router.add(Route{path: path, httpType: httpType, handler: routeHandler(handlerOrController), action: functionAction(handlerOrController)})
}

// add stores a new route on the root router, with this router's prefix in front
// of its path.
func (router *MyRouter) add(newRoute Route) *Route {
	root := router.rootRouter()
	newRoute.router = router
	newRoute.index = len(root.Handlers)
	newRoute.path = router.prefix + newRoute.path
	newRoute.owner = newRoute.httpType + " " + newRoute.path
	newRoute.source = callerOutsideRouter()

	root.Handlers = append(root.Handlers, newRoute)
	return &root.Handlers[newRoute.index]
}

// ---- Raw handler API: bypass param-injection/reflection entirely ----
// HandleGet registers a GET route with a plain http.HandlerFunc, e.g.:
//
//	adminRouter.HandleGet("/dashboard", func(w http.ResponseWriter, r *http.Request) {
//		w.Write([]byte("Hello from admin dashboard"))
//	})
func (router *MyRouter) HandleGet(path string, handler request.Handler) *Route {
	return router.rawHandler("GET", path, handler)
}

func (router *MyRouter) HandlePost(path string, handler request.Handler) *Route {
	return router.rawHandler("POST", path, handler)
}

func (router *MyRouter) HandlePut(path string, handler request.Handler) *Route {
	return router.rawHandler("PUT", path, handler)
}

func (router *MyRouter) HandleDelete(path string, handler request.Handler) *Route {
	return router.rawHandler("DELETE", path, handler)
}

func (router *MyRouter) HandlePatch(path string, handler request.Handler) *Route {
	return router.rawHandler("PATCH", path, handler)
}

func (router *MyRouter) HandleOptions(path string, handler request.Handler) *Route {
	return router.rawHandler("OPTIONS", path, handler)
}

// HandleQuery registers a QUERY route with a plain http.HandlerFunc.
func (router *MyRouter) HandleQuery(path string, handler request.Handler) *Route {
	return router.rawHandler("QUERY", path, handler)
}

// Route represents a registered HTTP endpoint with its layout, method, handler,
type Route struct {
	// router is the router or group the route was registered through; with index
	// it finds the route again (see current).
	router *MyRouter
	// Index: position in the root router's Handlers
	index int
	// path: Current URL path (already includes any Group()/Addprefix() prefixes)
	path string
	// HTTPType: define if it a GET, POST, PUT, DELETE, PATCH, OPTIONS or QUERY
	httpType string

	// name of the URL
	name string
	// handler: specific handler/controller for the URL
	handler request.Handler

	// action is what handler calls, for the check in RegisterRoutes; nil for a
	// raw handler (HandleGet, …), which gets the request as it is.
	action *routeAction

	// owner is who has the route's name in the route package (see
	// route.RegisterFor). It stays the same when the path changes afterwards.
	owner string

	// source is where the app registered the route, "file:line".
	source string

	// Middleware: the route's own middlewares, after those of its router
	middleware []middlewarestdlib.Middleware

	// maxBody, if set, replaces the server's request body limit for this route.
	maxBody int64

	// disabled routes are not registered (a Resource action left out by
	// Only/Except).
	disabled bool
}

// uploadReadTimeout is how long a route with MaxBody may take to receive its
// request body (the server's ReadTimeout would cut slow uploads off), and
// uploadAnswerTimeout is how long it then has for the answer: the server's
// WriteTimeout runs from the start of the request, so it would be over before a
// slow upload is.
const (
	uploadReadTimeout   = 15 * time.Minute
	uploadAnswerTimeout = 2 * time.Minute
)

// MaxBody lets this route accept request bodies up to n bytes (the server
// default is 10 MB) and gives it up to 15 minutes to receive the body, e.g.:
//
//	webrouter.Post("/chats/{id}/attachments", c, "Create").MaxBody(25 << 20)
//
// It is applied before any middleware reads the body.
func (router *Route) MaxBody(n int64) *Route {
	current := router.current()
	current.maxBody = n
	return current
}

// current is the route as stored in the root router's Handlers. Get/Post/…
// return a pointer into that slice, which goes stale once more routes are
// added (the slice grows into new memory); going through root and index
// makes Name, MaxBody and AddMiddleware change the real route even then.
func (router *Route) current() *Route {
	if router.router == nil {
		return router
	}
	root := router.router.rootRouter()
	if router.index >= len(root.Handlers) {
		return router
	}
	return &root.Handlers[router.index]
}

// httpHandler is an internal helper that constructs a Route (with parameter
// injection via routeHandler) and appends it to the root router's Handlers.
func (router *MyRouter) httpHandler(HTTPType string, path string, handler interface{}) *Route {
	return router.dispatch(HTTPType, path, handler)
}

// rawHandler is an internal helper that registers a plain http.HandlerFunc
// with no parameter extraction / reflection dispatch.
func (router *MyRouter) rawHandler(HTTPType string, path string, handler request.Handler) *Route {
	return router.add(Route{path: path, httpType: HTTPType, handler: handler})
}

// Take an controller function (handler) and wrap it in a net/http.ServeMux request
func routeHandler(handler interface{}) Modifier {
	return func(req *request.Requestbase) {
		request.CallUnknownFunc(handler, pathValues(req.R), req.W, req.R)
	}
}

// pathValues are the values the request's address has for the placeholders of
// its route, in the order of the path.
func pathValues(r *http.Request) []string {
	fields := pathFields(r.Pattern)
	values := make([]string, len(fields))
	for index, field := range fields {
		values[index] = r.PathValue(field)
	}
	return values
}

// pathFieldCache caches the placeholders per route pattern; there is a fixed
// set of patterns, so they are found once per route instead of per request.
var pathFieldCache sync.Map // pattern → []string

// pathFields are the names of the placeholders in a pattern such as
// "GET /posts/{post}/files/{path...}": "post" and "path". The end marker "{$}"
// is not one.
func pathFields(pattern string) []string {
	if cached, ok := pathFieldCache.Load(pattern); ok {
		return cached.([]string)
	}
	fields := route.Fields(pattern)
	pathFieldCache.Store(pattern, fields)
	return fields
}

// Name gives the route a unique name, for making its URL with route.URL,
// {{route "name" …}} in templates or Response.RedirectRoute. The name is
// registered at once, so a name used by another route panics here, at
// startup, and the URL works right away.
func (router *Route) Name(name string) *Route {
	current := router.current()
	if current.name != "" && current.name != name && !current.disabled {
		route.Unregister(current.name)
	}
	current.name = name
	current.registerName()
	return current
}

// registerName gives the route package the route's name with the path it has
// now. It panics when another route has the name.
func (router *Route) registerName() {
	if router.disabled {
		return
	}
	if err := route.RegisterFor(router.owner, router.name, router.httpType, router.path); err != nil {
		panic(err.Error())
	}
}

// AddMiddleware adds one or more route-specific middlewares to the Route.
// These are processed sequentially before reaching the route's final handler.
func (router *Route) AddMiddleware(middlewares ...middlewarestdlib.Middleware) *Route {
	current := router.current()
	current.middleware = append(current.middleware, middlewares...)
	return current
}

// GetURL returns the URL of a named route with its placeholders filled in,
// e.g. router.GetURL("posts.show", 1, 4). It is kept for older code; new code
// should call route.URL (or customrouter.URL), which also returns the error
// and takes models (route.Params) and maps.
//
// On an unknown name or a wrong number of values it logs the error and
// returns "".
func (myrouter *MyRouter) GetURL(name string, parameters ...any) string {
	u, err := route.URL(name, parameters...)
	if err != nil {
		slog.Error("customrouter: GetURL", "error", err)
		return ""
	}
	return u
}

// Addprefix puts a prefix in front of every route of this router and of the
// groups made from it, no matter whether they were added before or after. A
// prefix without a slash in front gets one, as in Group.
//
//	webrouter.SampleRouter().Addprefix("/sample") // /users is now /sample/users
func (myRouter *MyRouter) Addprefix(prefix string) *MyRouter {
	prefix = withSlash(prefix)
	myRouter.prependPrefix(prefix)

	root := myRouter.rootRouter()
	for index := range root.Handlers {
		registeredRoute := &root.Handlers[index]
		if registeredRoute.router.isWithin(myRouter) {
			registeredRoute.path = prefix + registeredRoute.path
			registeredRoute.registerName()
		}
	}
	return myRouter
}

// prependPrefix changes the prefix that routes added from now on get, on this
// router and on every group made from it.
func (myRouter *MyRouter) prependPrefix(prefix string) {
	myRouter.prefix = prefix + myRouter.prefix
	for _, group := range myRouter.groups {
		group.prependPrefix(prefix)
	}
}

// isWithin reports whether this router is other, or a group made from it.
func (myRouter *MyRouter) isWithin(other *MyRouter) bool {
	for router := myRouter; router != nil; router = router.parent {
		if router == other {
			return true
		}
	}
	return false
}

// AddmiddlewareGroup registers a group of global middlewares onto the router.
func (myRouter *MyRouter) AddmiddlewareGroup(middlewares middlewarestdlib.MiddlewareGroup) *MyRouter {
	myRouter.middlewares = append(myRouter.middlewares, middlewares...)
	return myRouter
}

// Addmiddleware appends a single global middleware to the router.
func (myRouter *MyRouter) Addmiddleware(middleware middlewarestdlib.Middleware) *MyRouter {
	myRouter.middlewares = append(myRouter.middlewares, middleware)
	return myRouter
}

// RegisterRoutes registers all defined router Handlers into the provided net/http.ServeMux,
// injecting route-specific middleware chains along the way. Paths are already fully
// resolved (prefixes baked in), so no extra prefix is applied here.
//
// It panics when a route can't work as it is written, e.g. because its action
// takes another number of values than the path has, with what is wrong with each
// (see checkRoutes). So the app doesn't start with a route that would fail, or
// change the wrong thing, when it is used.
func (router *MyRouter) RegisterRoutes(r *http.ServeMux) {
	checkRoutes(router.Handlers)

	for _, registeredRoute := range router.Handlers {
		if registeredRoute.disabled {
			continue
		}
		handler := chain(registeredRoute.withoutPreflight(), registeredRoute.middleware)
		r.Handle(registeredRoute.httpType+" "+registeredRoute.path, &endpoint{
			handler: chain(handler, registeredRoute.router.allMiddlewares()),
			maxBody: registeredRoute.maxBody,
		})

		saveNamedRoutes(registeredRoute)
	}
}

// endpoint is what the http.ServeMux has for a route.
type endpoint struct {
	handler request.Handler // the middlewares around the route's handler
	maxBody int64
}

func (registered *endpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if registered.maxBody > 0 {
		request.SetBodyLimit(r, registered.maxBody)
		now, controller := time.Now(), http.NewResponseController(w)
		_ = controller.SetReadDeadline(now.Add(uploadReadTimeout))
		_ = controller.SetWriteDeadline(now.Add(uploadReadTimeout + uploadAnswerTimeout))
	}
	registered.handler(&request.Requestbase{W: w, R: r})
}

// ServePreflight answers the question a browser asks before a request to this
// route from another site: an OPTIONS request, which the http.ServeMux has no
// route for. It goes through the route's middlewares, so the one with
// middleware.Cors can answer it; the route's own handler never runs. The app
// package calls it.
func (registered *endpoint) ServePreflight(w http.ResponseWriter, r *http.Request) {
	registered.handler(&request.Requestbase{W: w, R: r})
}

// withoutPreflight is the route's handler, which an OPTIONS request (see
// ServePreflight) never gets to unless the route is for OPTIONS.
func (router Route) withoutPreflight() request.Handler {
	if router.httpType == http.MethodOptions {
		return router.handler
	}
	return func(req *request.Requestbase) {
		if req.R.Method == http.MethodOptions {
			req.W.Header().Set("Allow", router.httpType)
			http.Error(req.W, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		router.handler(req)
	}
}

/*
func (router *MyRouter) RegisterRoutes(r *http.ServeMux) {
	for _, route := range router.Handlers {
		var handler = route.handler
		var middlewares = route.middleware
		var RouterMiddleware = router.middlewares

		switch route.httpType {
		case "GET", "POST", "PUT", "DELETE", "PATCH", "OPTIONS", "QUERY":
			r.HandleFunc(route.httpType+" "+route.path, chain(chain(handler, middlewares), RouterMiddleware))
		default:
			slog.Error("unsupported HTTP method", "method", route.httpType, "path", route.path)
		}

		saveNamedRoutes(route)
	}
}*/

// chain wraps an http.HandlerFunc with a slice of middlewares, processing them
// in reverse order (right to left / bottom to top).
/*func chain(handler http.HandlerFunc, middlewares middlewarestdlib.MiddlewareGroup) http.HandlerFunc {
	for i := len(middlewares) - 1; i >= 0; i-- {
		handler = middlewares[i](handler)
	}

	return handler
}*/

func chain(handler request.Handler, middlewares middlewarestdlib.MiddlewareGroup) request.Handler {
	for i := len(middlewares) - 1; i >= 0; i-- {
		handler = middlewares[i](handler)
	}
	return handler
}

// saveNamedRoutes registers a route's name again when the routes are
// registered on the mux. Route.Name has done it already, so normally this
// changes nothing; it panics if another route has taken the name.
func saveNamedRoutes(namedRoute Route) {
	if namedRoute.disabled {
		return
	}
	if namedRoute.name == "" {
		return
	}

	if err := route.Register(namedRoute.name, namedRoute.httpType, namedRoute.path); err != nil {
		panic(err.Error())
	}
}
