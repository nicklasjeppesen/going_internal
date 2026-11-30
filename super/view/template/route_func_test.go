package template

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/route"
)

type routedPost struct{ Workspace, ID int }

func (post routedPost) RouteParams() map[string]any {
	return map[string]any{"workspace": post.Workspace, "id": post.ID}
}

func TestRouteFunc(t *testing.T) {
	route.Reset()
	t.Cleanup(route.Reset)
	route.Register("posts.show", "GET", "/workspace/{workspace}/opslag/{id}")

	writeViews(t, map[string]string{
		"links.tmpl":  `{{define "links"}}<a href="{{route "posts.show" .Post}}">a</a> <a href="{{route "posts.show" 1 4}}">b</a>{{end}}`,
		"broken.tmpl": `{{define "broken"}}<a href="{{route "posts.show" 1}}">x</a>{{end}}`,
	})
	engine := New()

	html, err := engine.RenderTemplate("links", map[string]any{"Post": routedPost{3, 7}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `<a href="/workspace/3/opslag/7">a</a> <a href="/workspace/1/opslag/4">b</a>`; string(html) != want {
		t.Fatalf("got %s\nwant %s", html, want)
	}

	if _, err := engine.RenderTemplate("broken", nil); err == nil || !strings.Contains(err.Error(), "got 1 value") {
		t.Fatalf("a wrong route must fail the render, got %v", err)
	}

	// Through a view, the failed render is a 500, not a page with an empty link.
	view := TemplateView{BaseView: "route-test-" + t.Name()}.View("broken")
	recorder := httptest.NewRecorder()
	view(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusInternalServerError || strings.Contains(recorder.Body.String(), "<a href") {
		t.Fatalf("view: %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestQueryFunc(t *testing.T) {
	route.Reset()
	t.Cleanup(route.Reset)
	route.Register("posts.index", "GET", "/workspace/{workspace}/opslag")

	writeViews(t, map[string]string{
		"list.tmpl": `{{define "list"}}<a href="{{route "posts.index" 1 (query "side" 2 "q" "a&b")}}">x</a>{{end}}`,
		"odd.tmpl":  `{{define "odd"}}{{route "posts.index" 1 (query "side")}}{{end}}`,
	})
	engine := New()
	html, err := engine.RenderTemplate("list", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := `<a href="/workspace/1/opslag?q=a%26b&amp;side=2">x</a>`; string(html) != want {
		t.Fatalf("got %s\nwant %s", html, want)
	}
	if _, err := engine.RenderTemplate("odd", nil); err == nil || !strings.Contains(err.Error(), "key/value pairs") {
		t.Fatalf("an odd query must fail the render, got %v", err)
	}
}
