package customrouter

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/customrouter"
	"github.com/nicklasjeppesen/going_internal/super/request"
	"github.com/nicklasjeppesen/going_internal/super/response"
	"github.com/nicklasjeppesen/going_internal/super/route"
)

// answerController answers in every way an action can.
type answerController struct{ customrouter.BaseController }

type handler struct{}

func (*handler) ServeHTTP(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("handler")) }

func (*answerController) HandlerFunc(request.Requestbase) http.HandlerFunc { return say("func") }
func (*answerController) Handler(request.Requestbase) http.Handler         { return new(handler) }
func (*answerController) Pointer(request.Requestbase) *handler             { return new(handler) }
func (*answerController) Any(request.Requestbase) any                      { return say("any") }
func (*answerController) Redirect(request.Requestbase) response.RouteRedirect {
	return response.NewResponse().RedirectRoute("home")
}
func (*answerController) Failed(request.Requestbase) error { return errors.New("the secret reason") }
func (*answerController) FailedLast(request.Requestbase) (Result, error) {
	return say("not this"), errors.New("the secret reason")
}
func (*answerController) FailedNil(request.Requestbase) (Result, error) {
	return nil, errors.New("the secret reason")
}
func (*answerController) Fine(request.Requestbase) (Result, error) { return say("fine"), nil }
func (*answerController) Wrote(r request.Requestbase) Result {
	r.W.WriteHeader(http.StatusAccepted)
	r.W.Write([]byte("wrote"))
	return nil
}
func (*answerController) WroteHandler(r request.Requestbase) http.HandlerFunc {
	r.W.Write([]byte("wrote"))
	return nil
}
func (*answerController) WroteError(r request.Requestbase) error {
	r.W.Write([]byte("wrote"))
	return nil
}
func (*answerController) AnyNumber(request.Requestbase) any { return 4 }

// Answers of other types than a plain func(w, r) were empty pages with status
// 200, an error was dropped, and nil was a panic.
func TestWhatAnActionCanReturn(t *testing.T) {
	cleanRoutes(t)
	route.Register("home", "GET", "/home")
	for action, want := range map[string]struct {
		status int
		body   string
	}{
		"HandlerFunc":  {200, "func"},
		"Handler":      {200, "handler"},
		"Pointer":      {200, "handler"},
		"Any":          {200, "any"},
		"Failed":       {500, "Internal Server Error\n"},
		"FailedLast":   {500, "Internal Server Error\n"},
		"FailedNil":    {500, "Internal Server Error\n"},
		"Fine":         {200, "fine"},
		"Wrote":        {202, "wrote"},
		"WroteHandler": {200, "wrote"},
		"WroteError":   {200, "wrote"},
		"AnyNumber":    {500, "Internal Server Error\n"},
	} {
		router := customrouter.NewMyRouter()
		router.Get("/x", new(answerController), action)
		if status, body := call(t, router, "GET", "/x"); status != want.status || body != want.body {
			t.Errorf("%s: %d %q, want %d %q", action, status, body, want.status, want.body)
		}
	}

	router := customrouter.NewMyRouter()
	router.Get("/x", new(answerController), "Redirect")
	mux := http.NewServeMux()
	router.RegisterRoutes(mux)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest("GET", "/x", nil))
	if recorder.Code != http.StatusFound || recorder.Header().Get("Location") != "/home" {
		t.Errorf("Redirect: %d to %q", recorder.Code, recorder.Header().Get("Location"))
	}
}

// {path...} gave the action an empty text.
func TestRestOfThePathAsAValue(t *testing.T) {
	router := customrouter.NewMyRouter()
	router.Get("/files/{folder}/{path...}", func(w http.ResponseWriter, folder int, path string) {
		w.Write([]byte(path))
	})
	router.Get("/{$}", func(w http.ResponseWriter) { w.Write([]byte("front")) })
	for address, want := range map[string]string{
		"/files/4/a/b%2Fc.txt": "a/b/c.txt",
		"/files/4/":            "",
		"/":                    "front",
	} {
		if status, body := call(t, router, "GET", address); status != http.StatusOK || body != want {
			t.Errorf("%s = %d %q, want %q", address, status, body, want)
		}
	}
}
