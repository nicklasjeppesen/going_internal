package app

import "net/http"

// answerPreflight answers the question a browser asks before it sends a request
// such as a PUT, or a POST with JSON, to another site: an OPTIONS request with
// the method it wants to use (a CORS preflight). The router has only routes for
// the methods the app uses, so it would answer 405 before any middleware ran.
//
// The question goes to the route the real request would go to, through that
// route's middlewares, so the one with middleware.Cors answers. The route's
// handler doesn't run. An OPTIONS route of the app's own goes first.
func answerPreflight(router *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wanted := r.Header.Get("Access-Control-Request-Method")
		if r.Method == http.MethodOptions && wanted != "" && r.Header.Get("Origin") != "" {
			if _, pattern := router.Handler(r); pattern == "" {
				coming := r.WithContext(r.Context()) // a copy
				coming.Method = wanted
				handler, _ := router.Handler(coming)
				if route, isRoute := handler.(interface {
					ServePreflight(http.ResponseWriter, *http.Request)
				}); isRoute {
					route.ServePreflight(w, r)
					return
				}
			}
		}
		router.ServeHTTP(w, r)
	})
}
