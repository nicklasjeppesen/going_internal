package customrouter

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"

	middlewarestdlib "github.com/nicklasjeppesen/going_internal/super/middleware"

	"github.com/nicklasjeppesen/going_internal/super/internal/routelist"
)

// writeRoutes gives art route:list this router's routes, when it is what
// registers them.
func (router *MyRouter) writeRoutes() {
	file := os.Getenv(routelist.Variable)
	if file == "" {
		return
	}
	listed := []routelist.Route{}
	for _, registeredRoute := range router.Handlers {
		if registeredRoute.disabled {
			continue
		}
		listed = append(listed, routelist.Route{
			Method: registeredRoute.httpType,
			Path:   registeredRoute.path,
			Name:   registeredRoute.name,
			Action: registeredRoute.actionName(),
			Shared: middlewareNames(registeredRoute.router.allMiddlewares()),
			Own:    middlewareNames(registeredRoute.middleware),
		})
	}
	if err := routelist.Append(file, listed); err != nil {
		panic(fmt.Sprintf("customrouter: the list of routes can't be written: %v", err))
	}
}

// actionName is what answers the route, with its package:
// "controller.PostController.Show", or "func in routes.Webrouter" for one without
// a name.
func (router Route) actionName() string {
	var called string
	if router.action != nil {
		called = router.action.name
	} else {
		called = funcOf(router.handler).Name()
	}
	name, isInside := readableName(called)
	if isInside {
		return "func in " + name
	}
	return name
}

// middlewareNames are the names of the middlewares, without their package:
// "CsrfMiddleware", or "RateLimit(…)" for one that RateLimit has made.
func middlewareNames(middlewares []middlewarestdlib.Middleware) []string {
	names := make([]string, len(middlewares))
	for index, middleware := range middlewares {
		function := funcOf(middleware)
		name, isInside := readableName(function.Name())
		_, name, _ = strings.Cut(name, ".")
		switch {
		case isInside && (name == "init" || name == ""): // var Name = func(…), whose name Go doesn't keep
			file, line := function.FileLine(function.Entry())
			name = fmt.Sprintf("func at %s:%d", filepath.Base(file), line)
		case isInside:
			name += "(…)"
		}
		names[index] = name
	}
	return names
}

func funcOf(function any) *runtime.Func {
	return runtime.FuncForPC(reflect.ValueOf(function).Pointer())
}

// insideFunc is what Go puts after the name of a func for one written inside it.
var insideFunc = regexp.MustCompile(`(\.func\d+|\.\d+|\.gowrap\d+|-range\d+)+$`)

// readableName shortens Go's name of a func, such as
// "myapp/internal/routes.(*Guard).Check-fm", to "routes.Guard.Check". isInside is
// true for a func without a name of its own; name is then the one it is written
// in.
func readableName(full string) (name string, isInside bool) {
	name = strings.TrimSuffix(full[strings.LastIndex(full, "/")+1:], "-fm")
	outer := insideFunc.ReplaceAllString(name, "")
	return strings.NewReplacer("(*", "", ")", "", "*", "", "[...]", "").Replace(outer), outer != name
}
