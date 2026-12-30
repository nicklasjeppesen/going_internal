package request

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nicklasjeppesen/going_internal/super/constants"
	"github.com/nicklasjeppesen/going_internal/super/session"
)

type personForm struct {
	Name    string    `form:"name" json:"name" validate:"required"`
	Age     int       `form:"age" json:"years" validate:"required,min=18"`
	Height  float64   `form:"height"`
	Member  bool      `form:"member" json:"member"`
	Born    time.Time `form:"born" json:"born"`
	Teams   []int64   `form:"teams" json:"teams"`
	Address struct {
		Number int `form:"number"`
	} `form:"address" json:"address"`
}

// send posts the form to an action that must not run, and gives the answer.
func send(t *testing.T, body url.Values, headers map[string]string) (*http.Request, *httptest.ResponseRecorder) {
	t.Helper()
	posted := httptest.NewRequest(http.MethodPost, "/people", strings.NewReader(body.Encode()))
	posted.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for name, value := range headers {
		posted.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	CallUnknownFunc(func(RequestBodybase[*personForm]) { t.Error("the action ran") }, nil, recorder, posted)
	return posted, recorder
}

// A value that doesn't fit its field was a page with "Field Namespace:age
// ERROR:Invalid Integer Value 'abc'". It is an error at the field, together with
// what else is wrong with the form.
func TestWrongValueInAFormIsAnErrorAtTheField(t *testing.T) {
	t.Setenv(constants.APP_Key, "a-test-key-that-is-long-enough-for-going")
	_, recorder := send(t, url.Values{"age": {"abc"}, "height": {"tall"}},
		map[string]string{"Accept": "text/html,application/xhtml+xml", "Referer": "https://app.example/people/new"})

	if recorder.Code != http.StatusSeeOther || recorder.Header().Get("Location") != "https://app.example/people/new" {
		t.Fatalf("%d to %q, want 303 back to the form", recorder.Code, recorder.Header().Get("Location"))
	}
	next := httptest.NewRequest(http.MethodGet, "/people/new", nil)
	for _, cookie := range recorder.Result().Cookies() {
		next.AddCookie(cookie)
	}
	values := session.Get(next).Values
	var errors map[string][]string
	json.Unmarshal([]byte(values[constants.Errors].(string)), &errors)
	want := map[string][]string{
		"name":   {"Ugyldig værdi for regel 'required'"},
		"years":  {"Ugyldig værdi for regel 'numeric'"}, // only this, not that it is under 18 too
		"Height": {"Ugyldig værdi for regel 'numeric'"},
	}
	if !reflect.DeepEqual(errors, want) {
		t.Errorf("errors %v, want %v", errors, want)
	}
	if old := values[constants.Old].(string); !strings.Contains(old, `"age":"abc"`) {
		t.Errorf("the old input lacks what the user wrote: %s", old)
	}
}

func TestWrongValueFromAnotherCallerThanABrowser(t *testing.T) {
	body := url.Values{"name": {"Ada"}, "age": {"20"}, "member": {"perhaps"}, "born": {"yesterday"}, "teams": {"1", "x"}, "address.number": {"x"}}
	want := map[string][]string{
		"member":         {"Ugyldig værdi for regel 'boolean'"},
		"born":           {"Ugyldig værdi for regel 'datetime'"},
		"teams":          {"Ugyldig værdi for regel 'numeric'"},
		"address.number": {"Ugyldig værdi for regel 'numeric'"},
	}
	for name, headers := range map[string]map[string]string{
		"an API client": {"Accept": "application/json"},
		"no Accept":     {},
		"fetch":         {"Accept": "text/html", "X-Requested-With": "fetch"},
	} {
		_, recorder := send(t, body, headers)
		var answer struct{ Errors map[string][]string }
		if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil || recorder.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %q, want 422 and JSON", name, recorder.Code, recorder.Body)
		}
		if !reflect.DeepEqual(answer.Errors, want) {
			t.Errorf("%s: errors %v, want %v", name, answer.Errors, want)
		}
	}
}

func TestWrongValueInAMultipartForm(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	writer.WriteField("name", "Ada")
	writer.WriteField("age", "abc")
	writer.Close()
	posted := httptest.NewRequest(http.MethodPost, "/people", &body)
	posted.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()
	CallUnknownFunc(func(RequestBodybase[personForm]) { t.Error("the action ran") }, nil, recorder, posted)
	if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), `"years"`) {
		t.Errorf("%d %q", recorder.Code, recorder.Body)
	}
}

// Everything that fits still reaches the action, also a form that breaks its
// rules: that is for the action's own Validate.
func TestFormThatFitsReachesTheAction(t *testing.T) {
	posted := httptest.NewRequest(http.MethodPost, "/people", strings.NewReader("age=7&height=&teams=1&teams=2"))
	posted.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var got *personForm
	CallUnknownFunc(func(r RequestBodybase[*personForm]) { got = r.Body }, nil, httptest.NewRecorder(), posted)
	if got == nil || got.Age != 7 || got.Height != 0 || !reflect.DeepEqual(got.Teams, []int64{1, 2}) {
		t.Errorf("got %+v", got)
	}
}

// A body that isn't a form keeps its 400.
func TestWrongJSONIsStill400(t *testing.T) {
	posted := httptest.NewRequest(http.MethodPost, "/people", strings.NewReader(`{"years":"abc"}`))
	posted.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	CallUnknownFunc(func(RequestBodybase[*personForm]) { t.Error("the action ran") }, nil, recorder, posted)
	if recorder.Code != http.StatusBadRequest {
		t.Errorf("%d, want 400", recorder.Code)
	}
}
