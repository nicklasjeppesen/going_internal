package customrouter

import (
	"github.com/nicklasjeppesen/going_internal/super/route"
)

// Routes lists the routes registered on this router (named or not), sorted
// by path and method – like `rails routes`. It works before RegisterRoutes.
// Print it with route.Fprint(os.Stdout, router.Routes()).
func (router *MyRouter) Routes() []route.Info {
	root := router.rootRouter()
	infos := make([]route.Info, 0, len(root.Handlers))
	for _, registered := range root.Handlers {
		if registered.disabled {
			continue
		}
		infos = append(infos, route.Info{Name: registered.name, Method: registered.httpType, Path: registered.path})
	}
	route.SortInfos(infos)
	return infos
}

// RouteNames maps the name of every named route on this router to its number
// of placeholders, for route.Checker{Routes: …}. It works before
// RegisterRoutes.
func (router *MyRouter) RouteNames() map[string]int {
	names := map[string]int{}
	for _, info := range router.Routes() {
		if info.Name != "" {
			names[info.Name] = len(info.Fields())
		}
	}
	return names
}

// Route gives every controller that embeds BaseController a link to a named
// route, without importing the route package – like the path helpers of a
// Rails controller. Param, Query and Fragment can be chained; String (or
// URL, for the error) finishes it:
//
//	url := controller.Route("posts.show", post).Fragment("kommentar-7").String()
//	url := controller.Route("todos.show").Param("workspace", 4).Param("id", 17).String()
//
// For a redirect, chain on Response.RedirectRoute instead. See route.To.
func (BaseController) Route(name string, params ...any) route.Link {
	return route.To(name, params...)
}
