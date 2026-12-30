package request

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type noteForm struct {
	Text string `form:"text" json:"text"`
}

// sendNote posts the body to an action with a limit on the request body, and
// gives the answer and the text the action got.
func sendNote(contentType string, body io.Reader, limit int64, before func(*http.Request)) (answer *httptest.ResponseRecorder, ran bool, text string) {
	answer = httptest.NewRecorder()
	posted := httptest.NewRequest(http.MethodPost, "/notes", body)
	posted.Header.Set("Content-Type", contentType)
	posted = LimitBody(answer, posted, 1000)
	SetBodyLimit(posted, limit) // as Route.MaxBody does
	if before != nil {
		before(posted)
	}
	CallUnknownFunc(func(r RequestBodybase[noteForm]) { ran, text = true, r.Body.Text }, nil, answer, posted)
	return answer, ran, text
}

// A body over the limit was answered 400 with the text of Go's error, as if
// something was wrong with what is in it. The CSRF check already answers 413.
func TestBodyOverTheLimitIs413(t *testing.T) {
	long := strings.Repeat("x", 5000)
	var file bytes.Buffer
	writer := multipart.NewWriter(&file)
	part, _ := writer.CreateFormFile("file", "long.txt")
	io.WriteString(part, long)
	writer.Close()

	for name, testCase := range map[string]struct{ contentType, body string }{
		"JSON":      {"application/json", `{"text":"` + long + `"}`},
		"a form":    {"application/x-www-form-urlencoded", "text=" + long},
		"multipart": {writer.FormDataContentType(), file.String()},
	} {
		answer, ran, _ := sendNote(testCase.contentType, strings.NewReader(testCase.body), 1000, nil)
		if ran || answer.Code != http.StatusRequestEntityTooLarge || answer.Body.String() != "Request body too large\n" {
			t.Errorf("%s: %d %q, ran %t; want 413", name, answer.Code, answer.Body, ran)
		}
		answer, ran, _ = sendNote(testCase.contentType, strings.NewReader(testCase.body), 10000, nil)
		if !ran || answer.Code != http.StatusOK {
			t.Errorf("%s under the limit: %d %q, ran %t", name, answer.Code, answer.Body, ran)
		}
	}
}

// Something that reads the form before the action, such as
// RateLimit(…, ByIPAndFormValue("email")), hid that the body was too large: the
// action ran with an empty form.
func TestBodyOverTheLimitReadBeforeTheAction(t *testing.T) {
	answer, ran, text := sendNote("application/x-www-form-urlencoded", strings.NewReader("text="+strings.Repeat("x", 5000)), 1000,
		func(posted *http.Request) { posted.FormValue("text") })
	if ran || answer.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("%d %q, ran %t with a text of %d; want 413", answer.Code, answer.Body, ran, len(text))
	}
}

// net/http reads at most 10 MB of a form that isn't multipart, unless it knows
// that the body has a limit already. MaxBody(25 << 20) didn't help.
func TestFormOver10MBOnARouteThatAllowsIt(t *testing.T) {
	const size = 12 << 20
	answer, ran, text := sendNote("application/x-www-form-urlencoded", strings.NewReader("text="+strings.Repeat("x", size)), 25<<20, nil)
	if !ran || len(text) != size {
		t.Errorf("%d %q, ran %t with a text of %d", answer.Code, answer.Body, ran, len(text))
	}
}
