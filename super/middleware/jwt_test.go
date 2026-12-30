package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/request"
	"github.com/nicklasjeppesen/going_internal/super/route"
	"github.com/nicklasjeppesen/going_internal/super/security"
)

// Without a login the browser was sent back to the page it came from. When that
// page needs a login too, it went round until the browser gave up.
func TestJWTWithoutALogin(t *testing.T) {
	visit := func(address, accept string) *httptest.ResponseRecorder {
		visited := httptest.NewRequest(http.MethodGet, address, nil)
		visited.Header.Set("Accept", accept)
		visited.Header.Set("Referer", "http://example.com/dashboard") // needs a login itself
		recorder := httptest.NewRecorder()
		JWTMiddleware(func(*request.Requestbase) { t.Error("let through without a login") })(&request.Requestbase{W: recorder, R: visited})
		return recorder
	}

	route.Reset()
	t.Cleanup(route.Reset)
	if answer := visit("/dashboard", "text/html"); answer.Code != http.StatusUnauthorized {
		t.Errorf("no route named login: %d to %q, want 401", answer.Code, answer.Header().Get("Location"))
	}

	route.Register("login", http.MethodGet, "/session/new")
	if answer := visit("/dashboard", "text/html,*/*"); answer.Code != http.StatusSeeOther || answer.Header().Get("Location") != "/session/new" {
		t.Errorf("a browser: %d to %q, want 303 to the login page", answer.Code, answer.Header().Get("Location"))
	}
	if answer := visit("/session/new", "text/html"); answer.Code != http.StatusUnauthorized {
		t.Errorf("the login page itself: %d, want 401", answer.Code)
	}
	if answer := visit("/dashboard", "application/json"); answer.Code != http.StatusUnauthorized {
		t.Errorf("an API client: %d, want 401", answer.Code)
	}
}

// The CSRF cookie was only sent to pages in the same folder as the one that set
// it, so a form on /admin/users/ couldn't post to /logout.
func TestCsrfCookieIsForTheWholeSite(t *testing.T) {
	recorder := httptest.NewRecorder()
	CsrfMiddleware(func(*request.Requestbase) {})(&request.Requestbase{W: recorder, R: httptest.NewRequest(http.MethodGet, "/admin/users/", nil)})
	security.Logout(recorder) // must take the same cookie away
	cookies := recorder.Result().Cookies()
	if len(cookies) != 3 {
		t.Fatalf("%d cookies, want the CSRF cookie and the two that are deleted", len(cookies))
	}
	for _, cookie := range cookies {
		if cookie.Path != "/" {
			t.Errorf("%s has path %q, want /", cookie.Name, cookie.Path)
		}
	}
}
