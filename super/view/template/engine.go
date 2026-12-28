package template

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"maps"
	"path/filepath"
	"strings"

	"github.com/nicklasjeppesen/going_internal/super/constants"
	"github.com/nicklasjeppesen/going_internal/super/route"
)

type Engine struct {
	templates *template.Template
	funcs     template.FuncMap

	// parseErrors holds the templates that could not be parsed (file and
	// line), so a later "could not find view" can point at the real cause.
	parseErrors []error
}

func New(customFuncs ...template.FuncMap) *Engine {

	engine := &Engine{
		funcs: template.FuncMap{},
	}

	engine.registerCoreFunctions()

	// Register any custom view functions (e.g. from the app's View Helper)
	for _, m := range customFuncs {
		maps.Copy(engine.funcs, m)
	}

	engine.loadTemplates()

	return engine
}

func (e *Engine) loadTemplates() {

	e.templates = template.New("").Funcs(e.funcs)

	walkErr := filepath.WalkDir("internal/resources/views",
		func(path string, d fs.DirEntry, err error) error {

			if err != nil {
				return err
			}

			if !d.IsDir() && (strings.HasSuffix(path, ".template") || strings.HasSuffix(path, ".tmpl") || strings.HasSuffix(path, ".html")) {
				if _, err := e.templates.ParseFiles(path); err != nil {
					// Report the broken template and keep loading the others;
					// stopping here would hide every template after it.
					parseErr := fmt.Errorf("template %s: %w", path, err)
					e.parseErrors = append(e.parseErrors, parseErr)
					slog.Error("template parse error", "error", parseErr)
				}
			}
			return nil
		})
	if walkErr != nil {
		e.parseErrors = append(e.parseErrors, walkErr)
		slog.Error("template load error", "error", walkErr)
	}

	e.templates.Option("missingkey=error")
}

// parseErrorDetails describes the templates that failed to parse, for error
// pages; empty if all templates parsed.
func (e *Engine) parseErrorDetails() string {
	if len(e.parseErrors) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\nTemplates that could not be parsed:")
	for _, err := range e.parseErrors {
		b.WriteString("\n  " + err.Error())
	}
	return b.String()
}

func (e *Engine) registerCoreFunctions() {

	e.funcs["render"] = func(name string, data any) (template.HTML, error) {
		return e.RenderTemplate(name, data)
	}

	e.funcs["old"] = func(key string, data map[string]any) any {
		return e.RenderOld(key, data)
	}

	e.funcs["component"] = func(name string, values ...interface{}) (template.HTML, error) {
		return e.RenderComponent(name, values...)
	}

	e.funcs["csrf_token"] = func(data map[string]any) template.HTML {
		return e.renderCsrf_Token(data)
	}

	// route gives the URL of a named route, e.g. {{route "posts.show" .Post}}
	// or {{route "posts.show" .Workspace.ID .Post.ID}}; see route.URL. A wrong
	// name or number of values fails the render instead of printing a broken
	// link.
	e.funcs["route"] = route.URL

	// query builds a route.Query from key/value pairs, for a query string:
	// {{route "posts.index" .Workspace (query "side" 2 "tag" .Tag)}}.
	e.funcs["query"] = func(pairs ...any) (route.Query, error) {
		if len(pairs)%2 != 0 {
			return nil, fmt.Errorf("query needs key/value pairs, got %d values", len(pairs))
		}
		query := make(route.Query, len(pairs)/2)
		for index := 0; index < len(pairs); index += 2 {
			key, isString := pairs[index].(string)
			if !isString {
				return nil, fmt.Errorf("query: key %v is not a string", pairs[index])
			}
			query[key] = pairs[index+1]
		}
		return query, nil
	}

}

func (e *Engine) renderCsrf_Token(data map[string]any) template.HTML {

	token := ""
	if _, exists := data["csrf_token"]; exists == true {
		token = data["csrf_token"].(string)
	}

	return template.HTML(`<input type="hidden" name="csrf_token" value="` +
		template.HTMLEscapeString(token) +
		`">`)

}

func (e *Engine) RenderComponent(name string, args ...any) (template.HTML, error) {
	// 1. Valider (Key + Value)
	if len(args)%2 != 0 {
		return "", fmt.Errorf("RenderComponent '%s' Has an uneven number of argument", name)
	}

	// 2. Build "dict"
	props := make(map[string]interface{}, len(args)/2)
	for i := 0; i < len(args); i += 2 {
		key, ok := args[i].(string)
		if !ok {
			return "", fmt.Errorf("Component %s: key Has to been a string", name)
		}
		props[key] = args[i+1]
	}

	// 3. Render the component into a buffer
	var buf bytes.Buffer
	err := e.templates.ExecuteTemplate(&buf, name, props)
	if err != nil {
		return "", err
	}

	// 4. Return as template.HTML so Go doesn't escape our HTML tags
	return template.HTML(buf.String()), nil
}

func (e *Engine) RenderTemplate(name string, data any) (template.HTML, error) {
	var buf bytes.Buffer
	err := e.templates.ExecuteTemplate(&buf, name, data)
	if err != nil {
		return "", err
	}

	return template.HTML(buf.String()), nil
}

func (e *Engine) RenderOld(key string, data map[string]any) any {
	if val, exists := data[constants.Old]; exists {
		if oldMap, ok := val.(map[string]any); ok {
			if oldVal, found := oldMap[key]; found {
				return oldVal
			}
		}
	}
	return "" // Return empty string if value does not exists
}
