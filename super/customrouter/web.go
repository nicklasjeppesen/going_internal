// Package customrouter implements a custom HTTP router that wraps around net/http.ServeMux.
// It supports route grouping, automatic extraction of path parameters, named routes,
// and middleware chaining at both route and router levels.
package customrouter

import (
	"log/slog"
	"net/http"
	"regexp"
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

	// middlewares holds the middlewares that will be attached to every route
	// registered through this router (or a group derived from it).
	middlewares []middlewarestdlib.Middleware

	// prefix is prepended to every URL path registered through this router.
	prefix string

	// root points to the top-level MyRouter that owns Handlers. nil if this *is* the root.
	root *MyRouter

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
	if router.root != nil {
		return router.root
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
func (router *MyRouter) Group(prefix string) *MyRouter {
	return &MyRouter{
		prefix:      router.prefix + prefix,
		middlewares: router.inheritedMiddlewares(),
		root:        router.rootRouter(),
	}
}

// inheritedMiddlewares are the middlewares a route or sub-group registered
// through this router gets. The root router's own middlewares are left out:
// RegisterRoutes wraps every route in them, so copying them here as well would
// run them twice (e.g. CSRF) – no matter whether they were added before or after
// the groups and routes were created.
func (router *MyRouter) inheritedMiddlewares() []middlewarestdlib.Middleware {
	if router.root == nil {
		return nil
	}
	return append([]middlewarestdlib.Middleware{}, router.middlewares...)
}

// Middleware appends one or more middlewares to this router/group. Every route
// registered afterwards through this router (or further groups derived from it)
// will pass through these middlewares. Returns itself to allow chaining, e.g.:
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
	root := router.rootRouter()

	var modifier Modifier
	if len(methodName) > 0 {
		modifier = buildControllerAction(root.container, handlerOrController, methodName[0])
	} else {
		modifier = routeHandler(handlerOrController)
	}

	newRoute := Route{
		root:       root,
		index:      len(root.Handlers),
		path:       router.prefix + path,
		httpType:   httpType,
		handler:    modifier,
		middleware: router.inheritedMiddlewares(),
	}

	root.Handlers = append(root.Handlers, newRoute)
	return &root.Handlers[len(root.Handlers)-1]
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
	// root is the router whose Handlers hold this route; with index it finds
	// the route again (see current).
	root *MyRouter
	// Index: position in the webrouter list
	index int
	// path: Current URL path (already includes any Group()/Addprefix() prefixes)
	path string
	// HTTPType: define if it a GET, POST, PUT, DELETE, PATCH, OPTIONS or QUERY
	httpType string

	// name of the URL
	name string
	// handler: specific handler/controller for the URL
	handler request.Handler

	// Middleware: list of middlewares that have to return true, to reach the URL
	middleware []middlewarestdlib.Middleware

	// maxBody, if set, replaces the server's request body limit for this route.
	maxBody int64

	// disabled routes are not registered (a Resource action left out by
	// Only/Except).
	disabled bool
}

// uploadReadTimeout is how long a route with MaxBody may take to receive its
// request body (the server's ReadTimeout would cut slow uploads off).
const uploadReadTimeout = 15 * time.Minute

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
	if router.root == nil || router.index >= len(router.root.Handlers) {
		return router
	}
	return &router.root.Handlers[router.index]
}

// httpHandler is an internal helper that constructs a Route (with parameter
// injection via routeHandler) and appends it to the root router's Handlers.
func (router *MyRouter) httpHandler(HTTPType string, path string, handler interface{}) *Route {
	root := router.rootRouter()

	newRoute := Route{
		root:       root,
		index:      len(root.Handlers),
		path:       router.prefix + path,
		httpType:   HTTPType,
		handler:    routeHandler(handler),
		middleware: router.inheritedMiddlewares(),
	}

	root.Handlers = append(root.Handlers, newRoute)
	return &root.Handlers[len(root.Handlers)-1]
}

// rawHandler is an internal helper that registers a plain http.HandlerFunc
// with no parameter extraction / reflection dispatch.
func (router *MyRouter) rawHandler(HTTPType string, path string, handler request.Handler) *Route {
	root := router.rootRouter()

	newRoute := Route{
		root:       root,
		index:      len(root.Handlers),
		path:       router.prefix + path,
		httpType:   HTTPType,
		handler:    handler,
		middleware: router.inheritedMiddlewares(),
	}

	root.Handlers = append(root.Handlers, newRoute)
	return &root.Handlers[len(root.Handlers)-1]
}

// Take an controller function (handler) and wrap it in a net/http.ServeMux request
func routeHandler(handler interface{}) Modifier {
	return func(req *request.Requestbase) {
		var urlParamKeys = extractPathParams(req.R.Pattern)
		var urlParam = []string{}
		for _, key := range urlParamKeys {
			urlParam = append(urlParam, req.R.PathValue(key))
		}
		request.CallUnknownFunc(handler, urlParam, req.W, req.R)
	}
}

var pathParamPattern = regexp.MustCompile(`\{([^\}]+)\}`)

// pathParamCache caches the parameter keys per route pattern; there is a fixed
// set of patterns, so it is computed once per route instead of per request.
var pathParamCache sync.Map // pattern → []string

// ExtractPathParams extracts parameter keys from a path like "/helloworld/{id}/{world}"
func extractPathParams(pathTemplate string) []string {
	if cached, ok := pathParamCache.Load(pathTemplate); ok {
		return cached.([]string)
	}

	matches := pathParamPattern.FindAllStringSubmatch(pathTemplate, -1)

	var params []string
	for _, match := range matches {
		if len(match) > 1 {
			params = append(params, match[1])
		}
	}
	pathParamCache.Store(pathTemplate, params)
	return params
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
	if !current.disabled {
		if err := route.Register(name, current.httpType, current.path); err != nil {
			panic(err.Error())
		}
	}
	return current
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

// Addprefix prepends a prefix string to the router's existing prefix configuration.
// Note: only affects routes registered *after* this call, since prefixes are now
// baked into each route's path at registration time (needed for Group() to work).
func (myRouter *MyRouter) Addprefix(prefix string) *MyRouter {
	myRouter.prefix = prefix + myRouter.prefix
	return myRouter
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
func (router *MyRouter) RegisterRoutes(r *http.ServeMux) {
	for _, registeredRoute := range router.Handlers {
		if registeredRoute.disabled {
			continue
		}
		final := chain(chain(registeredRoute.handler, registeredRoute.middleware), router.middlewares)

		maxBody := registeredRoute.maxBody
		r.HandleFunc(registeredRoute.httpType+" "+registeredRoute.path, func(w http.ResponseWriter, req *http.Request) {
			if maxBody > 0 {
				request.SetBodyLimit(req, maxBody)
				_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadReadTimeout))
			}
			final(&request.Requestbase{W: w, R: req})
		})

		saveNamedRoutes(registeredRoute)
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
