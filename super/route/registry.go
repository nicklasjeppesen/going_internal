package route

import (
	"fmt"
	"io"
	"sort"
	"sync"
	"text/tabwriter"

	"github.com/nicklasjeppesen/going_internal/super/global"
)

// Info describes one named route, for route listings and checks.
type Info struct {
	Name   string
	Method string
	Path   string
}

// Fields are the names of the route's placeholders, in path order.
func (info Info) Fields() []string { return compile(info.Path).fields }

// registeredRoute is one entry in the registry: the route and its path,
// split up once so URL does not have to parse it on every call.
type registeredRoute struct {
	owner   string
	method  string
	pattern *pattern
}

var (
	registryMutex sync.RWMutex
	registry      = map[string]*registeredRoute{}
)

// Register stores a named route. The router calls it when a route gets its
// name (Route.Name), so the name works at once; an app normally never calls
// it.
//
// Registering the same name again with the same method and path does nothing
// (an app may build its router more than once, e.g. in tests). The same name
// for another route is an error.
func Register(name, method, path string) error {
	return RegisterFor(method+" "+path, name, method, path)
}

// RegisterFor is Register for a router that changes a route after naming it,
// like a Resource whose segments are set after its name. owner identifies the
// route across such changes and across builds of the router (e.g. the
// resource path and action): the same owner may take its name again with
// another method or path; anyone else gets an error.
func RegisterFor(owner, name, method, path string) error {
	if name == "" {
		return nil
	}
	registryMutex.Lock()
	defer registryMutex.Unlock()
	if existing, exists := registry[name]; exists {
		if existing.method == method && existing.pattern.path == path {
			return nil // the same route again; it keeps its owner
		}
		if existing.owner != owner {
			return fmt.Errorf("route: the name %q is used by two routes: %s %s and %s %s",
				name, existing.method, existing.pattern.path, method, path)
		}
	}
	registry[name] = &registeredRoute{owner: owner, method: method, pattern: compile(path)}
	global.SetRouteNamedMap(name, path) // read by db.AddRoutes
	return nil
}

// Unregister forgets a named route. The router calls it when a route is
// renamed or left out (Resource.Only/Except).
func Unregister(name string) {
	registryMutex.Lock()
	defer registryMutex.Unlock()
	delete(registry, name)
	delete(global.GetRouteNamedMap(), name)
}

// Reset forgets every named route, e.g. between tests that register
// different routes under the same names.
func Reset() {
	registryMutex.Lock()
	defer registryMutex.Unlock()
	registry = map[string]*registeredRoute{}
	names := global.GetRouteNamedMap()
	for name := range names {
		delete(names, name)
	}
}

// Lookup is the path pattern of a named route, e.g.
// "/workspace/{workspace}/opslag/{id}".
func Lookup(name string) (string, bool) {
	found := lookup(name)
	if found == nil {
		return "", false
	}
	return found.pattern.path, true
}

func lookup(name string) *registeredRoute {
	registryMutex.RLock()
	defer registryMutex.RUnlock()
	return registry[name]
}

// List returns every named route, sorted by path and method – like
// `rails routes` or `php artisan route:list`.
func List() []Info {
	registryMutex.RLock()
	infos := make([]Info, 0, len(registry))
	for name, registered := range registry {
		infos = append(infos, Info{Name: name, Method: registered.method, Path: registered.pattern.path})
	}
	registryMutex.RUnlock()
	SortInfos(infos)
	return infos
}

// SortInfos sorts routes by path, then method, then name.
func SortInfos(infos []Info) {
	sort.Slice(infos, func(first, second int) bool {
		if infos[first].Path != infos[second].Path {
			return infos[first].Path < infos[second].Path
		}
		if infos[first].Method != infos[second].Method {
			return infos[first].Method < infos[second].Method
		}
		return infos[first].Name < infos[second].Name
	})
}

// Fprint writes routes as a table (method, path, name), e.g. for an app's own
// "routes" command:
//
//	route.Fprint(os.Stdout, route.List())
func Fprint(writer io.Writer, infos []Info) error {
	table := tabwriter.NewWriter(writer, 0, 4, 2, ' ', 0)
	fmt.Fprintln(table, "METHOD\tPATH\tNAME")
	for _, info := range infos {
		fmt.Fprintf(table, "%s\t%s\t%s\n", info.Method, info.Path, info.Name)
	}
	return table.Flush()
}
