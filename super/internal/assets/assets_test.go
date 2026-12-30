package assets

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

// The files built into the program, as the Inertia views have them, are served
// the same way as those in a folder (see the app package's test).
func TestFilesInTheProgram(t *testing.T) {
	files := Handler(http.FS(fstest.MapFS{
		"app.js":          {Data: []byte("script")},
		"img/logo.svg":    {Data: []byte("logo")},
		"docs/index.html": {Data: []byte("the docs")},
	}))
	for address, want := range map[string]int{
		"/app.js": http.StatusOK, "/img/logo.svg": http.StatusOK, "/docs/": http.StatusOK,
		"/": http.StatusNotFound, "/img/": http.StatusNotFound, "/img": http.StatusNotFound, "/none.js": http.StatusNotFound,
	} {
		recorder := httptest.NewRecorder()
		files.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, address, nil))
		if recorder.Code != want {
			t.Errorf("%s: %d, want %d", address, recorder.Code, want)
		}
	}
}
