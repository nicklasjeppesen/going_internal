package route

import (
	"fmt"
	"net/url"
)

// Link is a URL to a named route that is built step by step:
//
//	route.To("todos.show", todo).Query("vis", "flyt").Fragment("kommentarer").String()
//	// "/workspace/4/opgaver/17?vis=flyt#kommentarer"
//
//	route.To("todos.show").Param("workspace", 4).Param("id", 17).String()
//	// "/workspace/4/opgaver/17"
//
// A Link is a value: Param, Query and Fragment return a new Link and never
// change the one they are called on, so a Link can be shared and extended.
//
// Mistakes (an unknown name, a missing or extra value, an odd number of
// values to Query) are kept and reported when the link is finished:
// by URL (as an error) or String (as a panic).
type Link struct {
	name     string
	values   []any          // from To: a model or values in path order
	params   map[string]any // from Param
	queries  []Query
	fragment string
	err      error
}

// To starts a Link to the named route; params fill its placeholders as in
// URL (a model, or values in path order), and Param can give them by name.
// Controllers that embed customrouter.BaseController can write
// c.Route(name, params...) instead.
func To(name string, params ...any) Link {
	return Link{name: name, values: params}
}

// Query adds a query string, either as key/value pairs or as a route.Query:
//
//	link.Query("vis", "flyt", "side", 2)
//	link.Query(route.Query{"vis": "flyt"})
//
// Keys are sorted and values escaped (see Query). A key given twice is an
// error.
func (link Link) Query(pairs ...any) Link {
	if link.err != nil {
		return link
	}
	if len(pairs) == 1 {
		if query, isQuery := pairs[0].(Query); isQuery {
			link.queries = append(link.queries[:len(link.queries):len(link.queries)], query)
			return link
		}
	}
	if len(pairs)%2 != 0 {
		link.err = fmt.Errorf("route %q: Query needs key/value pairs or a route.Query, got %d values", link.name, len(pairs))
		return link
	}
	query := make(Query, len(pairs)/2)
	for index := 0; index < len(pairs); index += 2 {
		key, isString := pairs[index].(string)
		if !isString {
			link.err = fmt.Errorf("route %q: Query key %v is not a string", link.name, pairs[index])
			return link
		}
		query[key] = pairs[index+1]
	}
	link.queries = append(link.queries[:len(link.queries):len(link.queries)], query)
	return link
}

// Param fills one placeholder by name, in any order:
//
//	route.To("todos.show").Param("workspace", 4).Param("id", 17)
//
// It goes with a model or values in path order too: the names are filled
// first, the values in path order then fill the placeholders left, e.g.
// route.To("todos.show", 17).Param("workspace", 4). The name must be a
// placeholder of the route; a name given twice is an error.
func (link Link) Param(name string, value any) Link {
	if link.err != nil {
		return link
	}
	if _, given := link.params[name]; given {
		link.err = fmt.Errorf("route %q: Param gives {%s} twice", link.name, name)
		return link
	}
	params := make(map[string]any, len(link.params)+1)
	for key, existing := range link.params {
		params[key] = existing
	}
	params[name] = value
	link.params = params
	return link
}

// Fragment sets the part after "#", e.g. Fragment("kommentar-7"). It is
// escaped where needed; "" removes it.
func (link Link) Fragment(fragment string) Link {
	link.fragment = fragment
	return link
}

// URL is the finished URL, or why it cannot be made.
func (link Link) URL() (string, error) {
	if link.err != nil {
		return "", link.err
	}
	arguments := link.values
	if len(link.queries) > 0 || link.params != nil {
		arguments = make([]any, 0, len(link.values)+len(link.queries)+1)
		arguments = append(arguments, link.values...)
		if link.params != nil {
			arguments = append(arguments, link.params)
		}
		for _, query := range link.queries {
			arguments = append(arguments, query)
		}
	}
	generated, err := URL(link.name, arguments...)
	if err != nil {
		return "", err
	}
	if link.fragment != "" {
		generated += "#" + (&url.URL{Fragment: link.fragment}).EscapedFragment()
	}
	return generated, nil
}

// String is the finished URL. It panics on a mistake, like MustURL: a wrong
// route is a programming error that must not become a broken link.
func (link Link) String() string {
	generated, err := link.URL()
	if err != nil {
		panic(err.Error())
	}
	return generated
}
