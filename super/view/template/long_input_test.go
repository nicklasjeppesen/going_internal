package template

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/constants"
	"github.com/nicklasjeppesen/going_internal/super/response"
	"github.com/nicklasjeppesen/going_internal/super/session"
)

// A page that edits something shows the old input instead of the saved values
// when .hasold is true. A text left out because it was too long for the cookie
// would be an empty field there, and saved as one the next time.
func TestHasOldIsForTheWholeOldInput(t *testing.T) {
	for length, complete := range map[int]bool{10: true, 5000: false} {
		form := url.Values{"title": {"A title"}, "body": {strings.Repeat("x", length)}}
		posted := httptest.NewRequest(http.MethodPost, "/posts/1", strings.NewReader(form.Encode()))
		posted.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		posted.ParseForm()
		answer := httptest.NewRecorder()
		response.NewResponse().WithErrors("wrong").Back()(answer, posted)

		visit := httptest.NewRequest(http.MethodGet, "/posts/1/edit", nil)
		for _, cookie := range answer.Result().Cookies() {
			visit.AddCookie(cookie)
		}
		page := httptest.NewRecorder()
		data := getData(visit, page, "posts.edit")

		if data["haserrors"] != true || data["hasold"] != complete {
			t.Errorf("a text of %d: haserrors = %v, hasold = %v, want true and %t", length, data["haserrors"], data["hasold"], complete)
		}
		if old, _ := data[constants.Old].(map[string]any); old["title"] != "A title" {
			t.Errorf("a text of %d: old = %v", length, old)
		}

		// Shown once: the next page has nothing left of it.
		again := httptest.NewRequest(http.MethodGet, "/posts/1/edit", nil)
		for _, cookie := range page.Result().Cookies() {
			again.AddCookie(cookie)
		}
		if left := session.Get(again).Values; len(left) != 0 {
			t.Errorf("a text of %d: left in the session: %v", length, left)
		}
	}
}
