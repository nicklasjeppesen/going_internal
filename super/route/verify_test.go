package route

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyTemplates(t *testing.T) {
	setup(t)
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("good.tmpl", `{{define "good"}}
<a href="{{route "posts.show" .Post}}">x</a>
<a href="{{route "posts.show" 1 4}}">x</a>
<a href="{{route "posts.show" .Workspace.ID .Post.ID}}">x</a>
<a href="{{route "posts.show" .Workspace .Post.ID}}">x</a>
{{if .X}}{{range .Posts}}{{with .}}<a href="{{route "posts.index" .}}">{{end}}{{end}}{{end}}
{{template "other" (route "home")}}
{{route .DynamicName 1}}
{{end}}`)
	if err := VerifyTemplates(dir); err != nil {
		t.Fatalf("good templates: %v", err)
	}

	write("bad.html", `{{define "bad"}}
{{if .X}}<a href="{{route "posts.shw" .Post}}">{{end}}
{{route "posts.show" 1}}
{{route "home" .Post}}
{{route "posts.index" 1 2 3}}
{{end}}`)
	err := VerifyTemplates(dir)
	if err == nil {
		t.Fatal("bad templates passed")
	}
	message := err.Error()
	for _, want := range []string{
		`bad.html:2:`, `unknown route "posts.shw"`, "did you mean one of posts.index, posts.show",
		`bad.html:3:`, `route "posts.show" has 2 placeholder(s) but gets 1 value(s)`,
		`route "home" has 0 placeholder(s) but gets 1 value(s)`,
		`route "posts.index" has 1 placeholder(s) but gets 3 value(s)`,
	} {
		if !strings.Contains(message, want) {
			t.Errorf("error lacks %q:\n%s", want, message)
		}
	}
	if strings.Contains(message, "good.tmpl") {
		t.Errorf("good.tmpl reported:\n%s", message)
	}
}

func TestVerifyGoSource(t *testing.T) {
	setup(t)
	source := `package app

import (
	routes "github.com/nicklasjeppesen/going_internal/super/route"
	"github.com/nicklasjeppesen/going_internal/super/customrouter"
	other "example.com/other"
)

func links(post any, args []any) {
	routes.URL("posts.show", 1, 2)
	routes.MustURL("posts.show", post)
	routes.URL("posts.index", 1, routes.Query{"side": 2})
	resp.RedirectRoute("home")
	routes.URL("posts.show", args...)
	other.URL("not.a.route")        // another package: ignored
	name := "x"; routes.URL(name)      // not a literal: ignored

	routes.URL("posts.shw", 1, 2)        // line 18
	routes.MustURL("posts.show", 1)      // line 19
	routes.MustURL("home", 1)       // line 20
	resp.RedirectRoute("gone", post)   // line 21
	router.GetURL("posts.index", 1, 2) // line 22
	controller.Route("posts.show", 1)   // line 23
	routes.To("posts.show", 1, 2, 3)    // line 24
	controller.Route("posts.show", 1, 2).Fragment("x")
	routes.To("posts.index", 1).Query("side", 2)
	query := routes.Query{"side": 2}
	routes.MustURL("posts.index", 1, query) // a Query in a variable is not a placeholder value
	other.Route("not.a.route")              // another package: ignored
}
`
	err := Checker{}.GoSource("app.go", source)
	if err == nil {
		t.Fatal("bad calls passed")
	}
	message := err.Error()
	for _, want := range []string{
		`app.go:18:2: unknown route "posts.shw"`,
		`app.go:19:2: route "posts.show" has 2 placeholder(s) but gets 1 value(s)`,
		`app.go:20:2: route "home" has 0`,
		`app.go:21:2: unknown route "gone"`,
		`app.go:22:2: route "posts.index" has 1`,
		`app.go:23:2: route "posts.show" has 2`,
		`app.go:24:2: route "posts.show" has 2 placeholder(s) but gets 3 value(s)`,
	} {
		if !strings.Contains(message, want) {
			t.Errorf("error lacks %q:\n%s", want, message)
		}
	}
	if problemCount := strings.Count(message, "\n  "); problemCount != 7 {
		t.Errorf("want 7 problems, got %d:\n%s", problemCount, message)
	}

	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.go"), []byte(source), 0o644)
	os.MkdirAll(filepath.Join(dir, "vendor"), 0o755)
	os.WriteFile(filepath.Join(dir, "vendor", "v.go"), []byte(source), 0o644)
	err = VerifyGoFiles(dir)
	if err == nil || strings.Count(err.Error(), "\n  ") != 7 {
		t.Fatalf("VerifyGoFiles (vendor must be skipped): %v", err)
	}
}

func TestCheckerWithRouteMapAndVerifyRouteNames(t *testing.T) {
	Reset()
	t.Cleanup(Reset)
	checker := Checker{Routes: map[string]int{"a.show": 1}}
	if err := checker.TemplateText("t", `{{route "a.show" 1}}`); err != nil {
		t.Fatal(err)
	}
	if err := checker.TemplateText("t", `{{route "a.show"}}`); err == nil {
		t.Fatal("missing value passed")
	}

	setup(t)
	if err := VerifyRouteNames(map[string]int{"posts.show": 2, "home": 0}); err != nil {
		t.Fatal(err)
	}
	if err := VerifyRouteNames(map[string]int{"posts.show": 1, "nope": 0}); err == nil ||
		!strings.Contains(err.Error(), "nope") || !strings.Contains(err.Error(), "gets 1") {
		t.Fatalf("VerifyRouteNames: %v", err)
	}
}

func TestVerifySkipsQueries(t *testing.T) {
	setup(t)
	checker := Checker{}
	if err := checker.TemplateText("t", `{{route "posts.index" 1 (query "side" 2)}}{{route "home" (query "a" 1)}}`); err != nil {
		t.Fatalf("a (query …) is not a placeholder value: %v", err)
	}
	if err := checker.TemplateText("t", `{{route "home" 1 (query "a" 1)}}`); err == nil {
		t.Fatal("a value too many next to a query passed")
	}
}

// The Go check follows .Param/.Query/.Fragment chains: names given with
// .Param count as placeholders, unknown names are reported.
func TestVerifyGoChains(t *testing.T) {
	setup(t)
	source := `package app

import "github.com/nicklasjeppesen/going_internal/super/route"

func links(todo any, id int) {
	Response.RedirectRoute("posts.show").Param("workspace", 4).Param("id", 17).Query("vis", "flyt").Fragment("filer")
	route.To("posts.show", 17).Param("workspace", 4).Fragment("x").String()
	controller.Route("posts.show").Param("workspace", 4).Param("id", id).String()
	route.To("posts.show", todo).Fragment("x").String()
	key := "id"
	route.To("posts.show").Param("workspace", 4).Param(key, 17).String()
	route.To("posts.index").Param("workspace", 1).Query("side", 2).URL()

	Response.RedirectRoute("posts.show").Param("workspace", 4)                // line 14
	route.To("posts.show").Param("workspace", 4).Param("idd", 17).String()    // line 15
	route.To("posts.show", 1, 2).Param("id", 17).String()                     // line 16
	route.To("posts.index").Param("workspace", 1).Param("workspace", 2).URL() // line 17
	route.To("posts.shw").Param("workspace", 1).String()                      // line 18
}
`
	err := Checker{}.GoSource("app.go", source)
	if err == nil {
		t.Fatal("bad chains passed")
	}
	message := err.Error()
	for _, want := range []string{
		`app.go:14:2: route "posts.show" has 1 placeholder(s) besides [workspace] given by name but gets 0 value(s)`,
		`app.go:15:2: route "posts.show" has no placeholder {idd}`,
		`app.go:16:2: route "posts.show" has 1 placeholder(s) besides [id] given by name but gets 2 value(s)`,
		`app.go:17:2: route "posts.index": Param gives {workspace} twice`,
		`app.go:18:2: unknown route "posts.shw"`,
	} {
		if !strings.Contains(message, want) {
			t.Errorf("error lacks %q:\n%s", want, message)
		}
	}
	if problemCount := strings.Count(message, "\n  "); problemCount != 5 {
		t.Errorf("want 5 problems, got %d:\n%s", problemCount, message)
	}
}
