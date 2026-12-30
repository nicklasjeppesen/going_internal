package response

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/constants"
	"github.com/nicklasjeppesen/going_internal/super/session"
)

// browserCookieLimit is how long the name and the value of a cookie may be
// together: a browser throws a longer one away without a word.
const browserCookieLimit = 4096

func formPost(form url.Values) *http.Request {
	posted := httptest.NewRequest(http.MethodPost, "/posts", strings.NewReader(form.Encode()))
	posted.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	posted.ParseForm()
	return posted
}

// kept is what the next request finds in the session after the answer. An
// answer without a cookie, or with one a browser wouldn't take, fails the test.
func kept(t *testing.T, answer func(http.ResponseWriter, *http.Request), form url.Values) map[string]map[string]any {
	t.Helper()
	recorder := httptest.NewRecorder()
	answer(recorder, formPost(form))

	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("%d cookies, want the session's", len(cookies))
	}
	if length := len(cookies[0].Name) + len(cookies[0].Value); length > browserCookieLimit {
		t.Fatalf("the cookie is %d bytes, more than a browser takes", length)
	}
	next := httptest.NewRequest(http.MethodGet, "/posts/new", nil)
	next.AddCookie(cookies[0])

	found := map[string]map[string]any{}
	for name, value := range session.Get(next).Values {
		values := map[string]any{}
		if json.Unmarshal([]byte(value.(string)), &values) == nil {
			found[name.(string)] = values
		}
	}
	return found
}

// With a long text in the form the session cookie got too big and wasn't sent,
// so the user came back to an empty form that didn't say what was wrong.
func TestErrorsAreKeptWithALongTextInTheForm(t *testing.T) {
	answer := NewResponse().WithErrors(map[string]string{"age": "Must be a number"}).Back()
	// Every length around the one where the cookie is full, and far beyond it.
	lengths := []int{10, 3000, 5000, 1 << 20}
	for length := 1800; length < 2300; length++ {
		lengths = append(lengths, length)
	}
	for _, length := range lengths {
		found := kept(t, answer, url.Values{"title": {"A title"}, "age": {"abc"}, "body": {strings.Repeat("x", length)}})

		if messages, _ := found[constants.Errors]["age"].([]any); len(messages) != 1 || messages[0] != "Must be a number" {
			t.Fatalf("a text of %d: errors = %v", length, found[constants.Errors])
		}
		old := found[constants.Old]
		if old["title"] != "A title" || old["age"] != "abc" {
			t.Fatalf("a text of %d: the short fields are gone: %v", length, old)
		}
		body, hasBody := old["body"].(string)
		if hasBody && len(body) != length {
			t.Fatalf("a text of %d was cut to %d: it would be saved like that", length, len(body))
		}
		if hasBody != (length < 2000) && (length < 1900 || length > 2200) {
			t.Fatalf("a text of %d: is it there? %t", length, hasBody)
		}
	}
}

// The message of a redirect after a long text is saved was lost the same way.
func TestFlashIsKeptWithALongTextInTheForm(t *testing.T) {
	answer := NewResponse().With(map[string]string{"message": "Saved"}).Redirect("/posts")
	found := kept(t, answer, url.Values{"body": {strings.Repeat("x", 5000)}})
	if found[constants.Flash]["message"] != "Saved" {
		t.Fatalf("flash = %v", found[constants.Flash])
	}
}

// A form with a row for each of hundreds of people has more errors than there is
// room for: some of them are better than none.
func TestMoreErrorsThanThereIsRoomFor(t *testing.T) {
	form, problems := url.Values{}, map[string]string{}
	for row := range 500 {
		field := fmt.Sprintf("rows[%d].price", row)
		form.Set(field, "abc")
		problems[field] = "Must be a number"
	}
	found := kept(t, NewResponse().WithErrors(problems).Back(), form)
	if count := len(found[constants.Errors]); count < 20 || count == len(problems) {
		t.Fatalf("%d of %d errors were kept", count, len(problems))
	}
}
