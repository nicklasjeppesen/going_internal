// Package route generates URLs from named routes, so an app never builds a
// path by hand – like Rails' path helpers / url_for(@post) and Laravel's
// route('posts.show', $post).
//
// Routes get their names in the router:
//
//	ws := router.Group("/workspace/{workspace}")
//	ws.Get("/opslag/{id}", posts, "Show").Name("posts.show")
//
// and the app asks for the URL by name, from a controller, a model or a
// template:
//
//	route.URL("posts.show", 1, 4)                     // "/workspace/1/opslag/4", nil
//	route.URL("posts.show", post)                     // post implements route.Params
//	route.URL("posts.show", map[string]any{"workspace": 1, "id": 4})
//	route.URL("posts.index", 1, route.Query{"side": 2}) // "/workspace/1/opslag?side=2"
//	{{route "posts.show" .Post}}                      // in a template
//
// A wrong name, a missing value or a value too many is an error, never an
// empty or half-filled link. VerifyTemplates and VerifyGoFiles find such
// mistakes in a test, before a user clicks the link.
package route

import (
	"fmt"
	"net/url"
	"reflect"
	"sort"
)

// Params is implemented by models that know the values of their routes'
// placeholders, like Laravel's getRouteKey or Rails' to_param. The keys are
// placeholder names:
//
//	func (p Post) RouteParams() map[string]any {
//		return map[string]any{"workspace": p.BucketID, "id": p.ID}
//	}
//
//	route.URL("posts.show", post) // "/workspace/3/opslag/7"
type Params interface {
	RouteParams() map[string]any
}

// Key is implemented by values that stand for one placeholder when passed by
// position, e.g. a model passed as the {id} of a route:
//
//	func (p Post) RouteKey() any { return p.ID }
//
//	route.URL("posts.show", workspaceID, post)
type Key interface {
	RouteKey() any
}

// Query is added to a URL as its query string, e.g.
//
//	route.URL("posts.index", workspace, route.Query{"side": 2, "tag": []string{"a", "b"}})
//	// "/workspace/1/opslag?side=2&tag=a&tag=b"
//
// It is the only way to give values that are not placeholders: any other
// value too many is still an error. Keys are sorted, values are escaped, a
// slice gives the key once per element and a nil value leaves the key out.
// In a template: {{route "posts.index" .Workspace (query "side" 2)}}.
type Query map[string]any

// URL returns the path of the named route with its placeholders filled in.
//
// The values are given
//   - by name: route.Params models and maps (map[string]any,
//     map[string]string, map[string]int, map[string]int64); several are
//     merged (route.To(...).Param("id", 17) gives names one by one); and/or
//   - by position: one value per placeholder not given by name, in path
//     order. A value that implements route.Key gives its RouteKey().
//
// So all of these give "/workspace/1/opslag/4" for
// "/workspace/{workspace}/opslag/{id}":
//
//	URL("posts.show", 1, 4)
//	URL("posts.show", post)          // RouteParams: workspace and id
//	URL("posts.show", workspace, 4)  // RouteParams: workspace
//	URL("posts.show", map[string]any{"workspace": 1, "id": 4})
//
// A route.Query adds a query string. Values are path-escaped. An unknown
// name, a missing, empty or extra value is an error, and so is a value that
// would lead to another address, such as "..".
func URL(name string, params ...any) (string, error) {
	registered := lookup(name)
	if registered == nil {
		return "", fmt.Errorf("route: no route is named %q", name)
	}
	return fill(registered.pattern, params)
}

// MustURL is URL, but panics on an error. Use it where a wrong route is a
// programming mistake, e.g. in a model's URL method.
func MustURL(name string, params ...any) string {
	generated, err := URL(name, params...)
	if err != nil {
		panic(err.Error())
	}
	return generated
}

// Fill fills the placeholders of a path pattern that is not registered; see
// URL for the rules.
func Fill(path string, params ...any) (string, error) {
	return fill(compile(path), params)
}

func fill(compiled *pattern, params []any) (string, error) {
	var queries []Query
	pathParams := make([]any, 0, len(params))
	for _, param := range params {
		if query, isQuery := param.(Query); isQuery {
			queries = append(queries, query)
		} else {
			pathParams = append(pathParams, param)
		}
	}

	values, err := valuesFor(compiled.path, compiled.fields, pathParams)
	if err != nil {
		return "", err
	}
	if err := compiled.checkValues(values); err != nil {
		return "", err
	}
	generated := compiled.build(values)
	if len(queries) == 0 {
		return generated, nil
	}
	queryString, err := encodeQueries(queries)
	if err != nil {
		return "", fmt.Errorf("route %s: %w", compiled.path, err)
	}
	if queryString == "" {
		return generated, nil
	}
	return generated + "?" + queryString, nil
}

// encodeQueries merges the queries into one sorted, escaped query string.
func encodeQueries(queries []Query) (string, error) {
	encoded := url.Values{}
	for _, query := range queries {
		for key, value := range query {
			if value == nil || isNil(value) {
				continue
			}
			if _, already := encoded[key]; already {
				return "", fmt.Errorf("query key %q is given twice", key)
			}
			reflected := reflect.ValueOf(value)
			if reflected.Kind() == reflect.Slice && reflected.Type().Elem().Kind() != reflect.Uint8 {
				for index := 0; index < reflected.Len(); index++ {
					text, err := stringify(reflected.Index(index).Interface())
					if err != nil {
						return "", fmt.Errorf("query %q: %w", key, err)
					}
					encoded.Add(key, text)
				}
				continue
			}
			text, err := stringify(value)
			if err != nil {
				return "", fmt.Errorf("query %q: %w", key, err)
			}
			encoded.Set(key, text)
		}
	}
	return encoded.Encode(), nil
}

// valuesFor turns the params into one string per field: first the named
// values of the models and maps, then the positional values for the fields
// left, in path order.
func valuesFor(path string, fields []string, params []any) (map[string]string, error) {
	given := map[string]string{}
	var positional []any
	for _, param := range params {
		param = withPointerMethods(param)
		if !isNamed(param) {
			positional = append(positional, param)
			continue
		}
		named, err := namedValues(param)
		if err != nil {
			return nil, fmt.Errorf("route %s: %w", path, err)
		}
		for key, rawValue := range named {
			text, err := stringify(rawValue)
			if err != nil {
				return nil, fmt.Errorf("route %s: {%s}: %w", path, key, err)
			}
			if previous, duplicate := given[key]; duplicate && previous != text {
				return nil, fmt.Errorf("route %s: {%s} is given twice, as %q and %q", path, key, previous, text)
			}
			given[key] = text
		}
	}

	var extra []string
	for key := range given {
		if !contains(fields, key) {
			extra = append(extra, key)
		}
	}
	if len(extra) > 0 {
		sort.Strings(extra)
		return nil, fmt.Errorf("route %s: %v not in the path (the path has %v)", path, extra, fields)
	}

	values := make(map[string]string, len(fields))
	var unfilled []string
	for _, field := range fields {
		if value, found := given[field]; found {
			values[field] = value
		} else {
			unfilled = append(unfilled, field)
		}
	}
	if len(positional) != len(unfilled) {
		if len(given) == 0 {
			return nil, fmt.Errorf("route %s: has %d placeholder(s) %v but got %d value(s)", path, len(fields), fields, len(positional))
		}
		return nil, fmt.Errorf("route %s: missing %v; got %d more value(s) for them", path, unfilled, len(positional))
	}
	for index, field := range unfilled {
		text, err := stringify(positional[index])
		if err != nil {
			return nil, fmt.Errorf("route %s: {%s}: %w", path, field, err)
		}
		values[field] = text
	}

	for _, field := range fields {
		if values[field] == "" {
			return nil, fmt.Errorf("route %s: {%s} is empty", path, field)
		}
	}
	return values, nil
}

func isNamed(param any) bool {
	switch param.(type) {
	case Params, map[string]any, map[string]string, map[string]int, map[string]int64:
		return true
	}
	return false
}

func namedValues(param any) (map[string]any, error) {
	switch typed := param.(type) {
	case Params:
		if isNil(typed) {
			return nil, fmt.Errorf("got a nil %T", typed)
		}
		return typed.RouteParams(), nil
	case map[string]any:
		return typed, nil
	case map[string]string:
		return toAny(typed), nil
	case map[string]int:
		return toAny(typed), nil
	case map[string]int64:
		return toAny(typed), nil
	}
	return nil, fmt.Errorf("%T has no named values", param)
}

func toAny[V any](values map[string]V) map[string]any {
	converted := make(map[string]any, len(values))
	for key, value := range values {
		converted[key] = value
	}
	return converted
}

// withPointerMethods lets a model given by value work like one given by
// pointer: when RouteParams or RouteKey has a pointer receiver
// (func (post *Post) RouteParams()), a Post value does not have the method,
// so it would be taken as one positional value. Such a value is replaced by a
// pointer to a copy of it; anything else is returned as it is.
func withPointerMethods(value any) any {
	switch value.(type) {
	case Params, Key:
		return value
	}
	reflected := reflect.ValueOf(value)
	if !reflected.IsValid() || reflected.Kind() != reflect.Struct {
		return value
	}
	pointer := reflect.New(reflected.Type())
	pointer.Elem().Set(reflected)
	switch pointer.Interface().(type) {
	case Params, Key:
		return pointer.Interface()
	}
	return value
}

// stringify formats one value; pointers are followed and nil is an error.
func stringify(value any) (string, error) {
	if value == nil {
		return "", fmt.Errorf("value is nil")
	}
	value = withPointerMethods(value)
	if keyed, isKey := value.(Key); isKey && !isNil(value) {
		value = keyed.RouteKey()
	}
	if _, isStringer := value.(fmt.Stringer); !isStringer {
		reflected := reflect.ValueOf(value)
		for reflected.Kind() == reflect.Pointer {
			if reflected.IsNil() {
				return "", fmt.Errorf("value is a nil %s", reflected.Type())
			}
			reflected = reflected.Elem()
		}
		value = reflected.Interface()
	}
	return fmt.Sprint(value), nil
}

func isNil(value any) bool {
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface, reflect.Func:
		return reflected.IsNil()
	}
	return false
}

func contains(list []string, wanted string) bool {
	for _, item := range list {
		if item == wanted {
			return true
		}
	}
	return false
}
