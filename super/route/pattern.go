package route

import (
	"net/url"
	"strings"
)

// pattern is a route path split into fixed text and placeholders, once, so
// filling it in is only joining strings.
type pattern struct {
	path   string
	parts  []patternPart
	fields []string // placeholder names, in path order
}

// patternPart is either fixed text or one placeholder.
type patternPart struct {
	text     string // fixed text, when field is ""
	field    string // placeholder name
	wildcard bool   // "{name...}": the value may contain slashes
}

// compile splits a path like "/workspace/{workspace}/files/{path...}" into its
// parts. The end marker "{$}" matches nothing and is dropped.
func compile(path string) *pattern {
	compiled := &pattern{path: path}
	rest := path
	for rest != "" {
		start := strings.IndexByte(rest, '{')
		end := strings.IndexByte(rest[max(start, 0):], '}')
		if start < 0 || end < 0 {
			compiled.parts = append(compiled.parts, patternPart{text: rest})
			break
		}
		end += start
		if start > 0 {
			compiled.parts = append(compiled.parts, patternPart{text: rest[:start]})
		}
		inner := rest[start+1 : end]
		if inner != "$" {
			field := strings.TrimSuffix(inner, "...")
			compiled.parts = append(compiled.parts, patternPart{field: field, wildcard: field != inner})
			compiled.fields = append(compiled.fields, field)
		}
		rest = rest[end+1:]
	}
	return compiled
}

// Fields are the placeholder names of a path pattern, in order. A wildcard
// "{path...}" is the field "path"; the end marker "{$}" is not a field.
func Fields(path string) []string { return compile(path).fields }

// build joins the parts with the values, path-escaped. A wildcard keeps its
// slashes; every segment of it is escaped on its own.
func (compiled *pattern) build(values map[string]string) string {
	var builder strings.Builder
	builder.Grow(len(compiled.path) + 16)
	for _, part := range compiled.parts {
		switch {
		case part.field == "":
			builder.WriteString(part.text)
		case part.wildcard:
			for index, segment := range strings.Split(values[part.field], "/") {
				if index > 0 {
					builder.WriteByte('/')
				}
				builder.WriteString(url.PathEscape(segment))
			}
		default:
			builder.WriteString(url.PathEscape(values[part.field]))
		}
	}
	return builder.String()
}
