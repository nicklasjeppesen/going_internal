package response

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/route"
)

// redirectTarget runs a reply and returns its status and Location.
func redirectTarget(reply func(http.ResponseWriter, *http.Request)) (int, string) {
	recorder := httptest.NewRecorder()
	reply(recorder, httptest.NewRequest(http.MethodPost, "/x", nil))
	return recorder.Code, recorder.Header().Get("Location")
}

func TestRedirectRoute(t *testing.T) {
	route.Reset()
	t.Cleanup(route.Reset)
	route.Register("posts.show", "GET", "/workspace/{workspace}/opslag/{id}")
	route.Register("projects.archive", "GET", "/workspace/{workspace}/arkiv")

	response := NewResponse()
	cases := []struct {
		reply func(http.ResponseWriter, *http.Request)
		want  string
	}{
		{response.RedirectRoute("posts.show", 1, 4), "/workspace/1/opslag/4"},
		{response.RedirectRoute("projects.archive", 4).Fragment("papirkurv"), "/workspace/4/arkiv#papirkurv"},
		{response.RedirectRoute("posts.show", 4, 17).Query("vis", "flyt"), "/workspace/4/opslag/17?vis=flyt"},
		{response.RedirectRoute("posts.show", 4, 17).Query(route.Query{"vis": "flyt"}).Fragment("kommentar-2"), "/workspace/4/opslag/17?vis=flyt#kommentar-2"},
		{response.RedirectTo(route.To("posts.show", 4, 17).Fragment("x")), "/workspace/4/opslag/17#x"},
		{response.RedirectRoute("posts.show", 4, 17).Fragment("tjekliste"), "/workspace/4/opslag/17#tjekliste"},
		{response.RedirectRoute("posts.show").Param("workspace", 4).Param("id", 17).Query("vis", "flyt").Fragment("filer"), "/workspace/4/opslag/17?vis=flyt#filer"},
		{response.RedirectRoute("posts.show", 17).Param("workspace", 4), "/workspace/4/opslag/17"},
	}
	for index, testCase := range cases {
		if code, location := redirectTarget(testCase.reply); code != http.StatusFound || location != testCase.want {
			t.Errorf("case %d: %d to %q, want 302 to %q", index, code, location, testCase.want)
		}
	}

	// A RouteRedirect is a plain func(w, r), so a controller can return it as
	// its usual result type.
	type result = func(http.ResponseWriter, *http.Request)
	var _ result = response.RedirectRoute("posts.show", 1, 4).Fragment("x")

	// A mistake panics when the redirect runs, in the request.
	for _, wrong := range []RouteRedirect{
		response.RedirectRoute("posts.shw", 1, 4),
		response.RedirectRoute("posts.show", 1, 4).Query("vis"),
		response.RedirectRoute("posts.show").Param("workspace", 4),
	} {
		func() {
			defer func() {
				if recovered := recover(); recovered == nil || !strings.Contains(recovered.(string), "route") {
					t.Errorf("want a panic about the route, got %v", recovered)
				}
			}()
			redirectTarget(wrong)
		}()
	}
}
