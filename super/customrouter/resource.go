package customrouter

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/nicklasjeppesen/going_internal/super/route"
)

// The seven resource actions, in the order they are registered. They are
// also the controller method names a Resource looks for.
const (
	ActionIndex   = "Index"   // GET    /posts             list
	ActionCreate  = "Create"  // GET    /posts/new         form for a new one
	ActionStore   = "Store"   // POST   /posts             save the new one
	ActionShow    = "Show"    // GET    /posts/{id}        show one
	ActionEdit    = "Edit"    // GET    /posts/{id}/edit   edit form
	ActionUpdate  = "Update"  // PUT    /posts/{id}        save the changes
	ActionDestroy = "Destroy" // DELETE /posts/{id}        delete
)

var resourceActions = []string{ActionIndex, ActionCreate, ActionStore, ActionShow, ActionEdit, ActionUpdate, ActionDestroy}

// resourceAction is how one action is routed: method and the segment after
// the collection path (member actions also get /{param} first).
type resourceAction struct {
	method  string
	segment string
	member  bool
}

func defaultResourceActions() map[string]resourceAction {
	return map[string]resourceAction{
		ActionIndex:   {"GET", "", false},
		ActionCreate:  {"GET", "new", false},
		ActionStore:   {"POST", "", false},
		ActionShow:    {"GET", "", true},
		ActionEdit:    {"GET", "edit", true},
		ActionUpdate:  {"PUT", "", true},
		ActionDestroy: {"DELETE", "", true},
	}
}

// Resource is a set of CRUD routes for one controller, made by
// MyRouter.Resource. Its methods configure the routes and return the
// Resource, so they chain; call them before RegisterRoutes.
type Resource struct {
	router  *MyRouter
	path    string // collection path, without the router's prefix
	owner   string // who has the names in the route package, see Route.owner
	name    string
	param   string
	actions map[string]resourceAction
	index   map[string]int // action → position in the root router's Handlers
	only    []string       // from Only; nil when it wasn't called
	except  []string       // from Except
}

// Resource registers the CRUD routes of a controller under path, for the
// actions the controller has (methods Index, Create, Store, Show, Edit,
// Update, Destroy – the others are skipped):
//
//	posts := router.Resource("/posts", postController).Name("posts")
//
//	GET    /posts            Index    posts.index
//	GET    /posts/new        Create   posts.create
//	POST   /posts            Store    posts.store
//	GET    /posts/{id}       Show     posts.show
//	GET    /posts/{id}/edit  Edit     posts.edit
//	PUT    /posts/{id}       Update   posts.update
//	DELETE /posts/{id}       Destroy  posts.destroy
//
// The segments and methods can be changed, e.g. for Danish URLs and HTML
// forms (which can only GET and POST):
//
//	router.Resource("/opslag", c).Name("posts").
//		Segments("ny", "rediger").                       // /opslag/ny, /opslag/{id}/rediger
//		Action(customrouter.ActionUpdate, "POST", "").   // POST /opslag/{id}
//		Action(customrouter.ActionDestroy, "POST", "slet") // POST /opslag/{id}/slet
//
// The controller is used as with Get(path, controller, "Show"): a Loader
// gets its dependencies and BeforeAction/AfterAction hooks run.
func (router *MyRouter) Resource(path string, controller interface{}) *Resource {
	if controller == nil {
		panic("customrouter: Resource(" + path + ") needs a controller")
	}
	resource := &Resource{
		router:  router,
		path:    path,
		owner:   strings.TrimSuffix(router.prefix+path, "/"),
		param:   "id",
		actions: defaultResourceActions(),
		index:   map[string]int{},
	}

	controller = asPointer(controller)
	controllerValue := reflect.ValueOf(controller)
	for _, action := range resourceActions {
		if !controllerValue.MethodByName(action).IsValid() {
			continue
		}
		resource.index[action] = router.dispatch(resource.actions[action].method, "", controller, action).index
	}
	if len(resource.index) == 0 {
		panic(fmt.Sprintf("customrouter: Resource(%s): %T has none of the methods %s (check the pointer receiver)",
			path, controller, strings.Join(resourceActions, ", ")))
	}
	resource.apply()
	return resource
}

// Name sets the route names to name + "." + the action in lower case, e.g.
// Name("posts") gives posts.index, posts.create, … posts.destroy.
func (resource *Resource) Name(name string) *Resource {
	resource.name = name
	resource.apply()
	return resource
}

// Param sets the placeholder name of the member routes (default "id"), e.g.
// Param("post") gives /posts/{post}.
func (resource *Resource) Param(name string) *Resource {
	resource.param = strings.Trim(name, "{}")
	resource.apply()
	return resource
}

// Segments sets the path segments of the "new" form (default "new") and the
// edit form (default "edit"), e.g. Segments("ny", "rediger").
func (resource *Resource) Segments(newSegment, editSegment string) *Resource {
	resource.setSegment(ActionCreate, newSegment)
	resource.setSegment(ActionEdit, editSegment)
	resource.apply()
	return resource
}

func (resource *Resource) setSegment(action, segment string) {
	routing := resource.actions[action]
	routing.segment = strings.Trim(segment, "/")
	resource.actions[action] = routing
}

// Action changes how one action is routed: its HTTP method and the segment
// after the collection path (for Show, Edit, Update and Destroy, after
// /{id}). An empty segment means none, e.g.
//
//	Action(customrouter.ActionDestroy, "POST", "slet") // POST /posts/{id}/slet
func (resource *Resource) Action(action, method, segment string) *Resource {
	routing, ok := resource.actions[action]
	if !ok {
		panic(fmt.Sprintf("customrouter: Resource(%s).Action: unknown action %q (want one of %s)", resource.fullPath(), action, strings.Join(resourceActions, ", ")))
	}
	routing.method = strings.ToUpper(method)
	routing.segment = strings.Trim(segment, "/")
	resource.actions[action] = routing
	resource.apply()
	return resource
}

// Only keeps just the listed actions (of those the controller has). Together
// with Except, in any order, an action must be in Only and not in Except.
func (resource *Resource) Only(actions ...string) *Resource {
	resource.checkActions("Only", actions)
	resource.only = append([]string{}, actions...)
	resource.apply()
	return resource
}

// Except leaves out the listed actions, also when Only lists them or Except is
// called again with others.
func (resource *Resource) Except(actions ...string) *Resource {
	resource.checkActions("Except", actions)
	resource.except = append(resource.except, actions...)
	resource.apply()
	return resource
}

// checkActions panics on a name that isn't one of the seven actions: a misspelt
// one in Except would leave the route open.
func (resource *Resource) checkActions(method string, actions []string) {
	for _, action := range actions {
		if !containsFold(resourceActions, action) {
			panic(fmt.Sprintf("customrouter: Resource(%s).%s: unknown action %q (want one of %s)", resource.fullPath(), method, action, strings.Join(resourceActions, ", ")))
		}
	}
}

// enabled reports whether the resource routes the action.
func (resource *Resource) enabled(action string) bool {
	if _, found := resource.index[action]; !found {
		return false // the controller doesn't have it
	}
	if resource.only != nil && !containsFold(resource.only, action) {
		return false
	}
	return !containsFold(resource.except, action)
}

// Path is the path pattern of one action, e.g. "/posts/{id}/edit", or "" if
// the resource does not route it.
func (resource *Resource) Path(action string) string {
	if !resource.enabled(action) {
		return ""
	}
	return resource.pathFor(action)
}

// fullPath is the collection path with the prefix the router has now.
func (resource *Resource) fullPath() string {
	return strings.TrimSuffix(resource.router.prefix+resource.path, "/")
}

func (resource *Resource) pathFor(action string) string {
	routing := resource.actions[action]
	path := resource.fullPath()
	if routing.member {
		path += "/{" + resource.param + "}"
	}
	if routing.segment != "" {
		path += "/" + routing.segment
	}
	if path == "" {
		path = "/"
	}
	return path
}

// apply writes the current configuration into the registered routes and
// registers their names (first forgetting the names they had, so renaming a
// resource or leaving an action out frees the old names).
func (resource *Resource) apply() {
	routes := resource.router.rootRouter().Handlers
	for _, handlerIndex := range resource.index {
		if registered := &routes[handlerIndex]; registered.name != "" && !registered.disabled {
			route.Unregister(registered.name)
		}
	}
	for action, handlerIndex := range resource.index {
		registered := &routes[handlerIndex]
		registered.httpType = resource.actions[action].method
		registered.path = resource.pathFor(action)
		registered.owner = "resource " + resource.owner + " " + action
		registered.disabled = !resource.enabled(action)
		registered.name = ""
		if resource.name != "" {
			registered.name = resource.name + "." + strings.ToLower(action)
		}
	}
	for _, action := range resourceActions {
		if handlerIndex, routed := resource.index[action]; routed {
			routes[handlerIndex].registerName()
		}
	}
}
