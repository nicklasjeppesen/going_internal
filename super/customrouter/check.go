package customrouter

import (
	"fmt"
	"reflect"
	"runtime"
	"strings"

	"github.com/nicklasjeppesen/going_internal/super/internal/action"
	"github.com/nicklasjeppesen/going_internal/super/route"
)

// routeAction is what a route calls: a controller's method or a func.
type routeAction struct {
	name       string       // for messages, e.g. "*controller.PostController.Show"
	signature  reflect.Type // its type; not a func when the route was given something else
	controller interface{}  // the controller as Loader left it; nil for a func
}

// functionAction is the routeAction of a route given a func.
func functionAction(handler interface{}) *routeAction {
	called := &routeAction{signature: reflect.TypeOf(handler)}
	value := reflect.ValueOf(handler)
	if value.Kind() != reflect.Func {
		called.name = fmt.Sprintf("%T", handler)
	} else if function := runtime.FuncForPC(value.Pointer()); function != nil {
		called.name = strings.TrimSuffix(function.Name(), "-fm")
	}
	return called
}

// checkRoutes panics when some of the routes can't work as they are written, and
// says what is wrong with each and where it was registered. These are mistakes in
// the app that would otherwise first show when the route is used, or not at all.
func checkRoutes(routes []Route) {
	var problems []string
	for _, registeredRoute := range routes {
		if registeredRoute.disabled {
			continue
		}
		for _, problem := range registeredRoute.problems() {
			problems = append(problems, fmt.Sprintf("%s %s: %s\n    registered at %s", registeredRoute.httpType, registeredRoute.path, problem, registeredRoute.source))
		}
	}
	if len(problems) > 0 {
		panic(fmt.Sprintf("customrouter: %d mistake(s) in the routes:\n  %s", len(problems), strings.Join(problems, "\n  ")))
	}
}

// problems says what is wrong with the route:
//
//   - it has no func to call, or one with a parameter the router can't fill in or
//     an answer it can't send (see the action package)
//   - its action takes another number of values than the path has. They are given
//     in the path's order, so for /posts/{post}/comments/{id} an action with one
//     value would get the post as its comment. An action that takes none reads
//     them by name, with r.Param
//   - its controller has a hook with Only or Except for an action that doesn't
//     exist, so the hook wouldn't run where it was meant to
func (router Route) problems() []string {
	if router.action == nil {
		if router.handler == nil {
			return []string{"it has no handler"}
		}
		return nil
	}

	name, signature := router.action.name, router.action.signature
	if signature == nil {
		return []string{"it has no handler"}
	}
	if signature.Kind() != reflect.Func {
		return []string{name + ` isn't a func; for a controller, give the name of the method too: Get(path, controller, "Show")`}
	}

	var problems []string
	if err := action.Check(signature); err != nil {
		problems = append(problems, name+": "+err.Error())
	}
	fields, taken := route.Fields(router.path), action.PathValues(signature)
	switch {
	case taken > len(fields):
		problems = append(problems, fmt.Sprintf("%s takes %d value(s) from the path, which has %d: %v", name, taken, len(fields), fields))
	case taken > 0 && taken < len(fields):
		problems = append(problems, fmt.Sprintf("%s takes %d value(s) from the path, which has %d: %v. They are given in that order, so it would get {%s} first. "+
			"Take them all, or none and read them with r.Param(%q)", name, taken, len(fields), fields, fields[0], fields[len(fields)-1]))
	}
	return append(problems, router.action.hookProblems()...)
}

// hookProblems says which hooks of the controller name an action it doesn't
// have.
func (called *routeAction) hookProblems() []string {
	if called.controller == nil {
		return nil
	}
	var problems []string
	check := func(hook, method string, actions []string) {
		for _, action := range actions {
			if !hasMethod(called.controller, action) {
				problems = append(problems, fmt.Sprintf("%T has no action %q, which its %s has in %s(…)", called.controller, action, hook, method))
			}
		}
	}
	for _, before := range beforeActionsOf(called.controller) {
		check("BeforeAction", "Only", before.only)
		check("BeforeAction", "Except", before.except)
	}
	for _, after := range afterActionsOf(called.controller) {
		check("AfterAction", "Only", after.only)
		check("AfterAction", "Except", after.except)
	}
	return problems
}

// hasMethod reports whether the controller has a method of that name, in upper
// or lower case as hooks match it.
func hasMethod(controller interface{}, name string) bool {
	controllerType := reflect.TypeOf(controller)
	for index := range controllerType.NumMethod() {
		if strings.EqualFold(controllerType.Method(index).Name, name) {
			return true
		}
	}
	return false
}

// callerOutsideRouter is the place in the app that called the router,
// "file:line".
func callerOutsideRouter() string {
	thisPackage := reflect.TypeFor[MyRouter]().PkgPath() + "."
	callers := make([]uintptr, 16)
	frames := runtime.CallersFrames(callers[:runtime.Callers(2, callers)])
	for {
		frame, more := frames.Next()
		if !strings.HasPrefix(frame.Function, thisPackage) || !more {
			return fmt.Sprintf("%s:%d", frame.File, frame.Line)
		}
	}
}
