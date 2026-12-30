package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// TestWithServiceWorkerAllowed_SetsRootScopeHeader guards the Service-Worker-Allowed
// header on asset responses. Without it, a service worker served from /assets/...
// cannot be registered with the root scope "/" (the browser rejects the scope as
// not being "under" the service worker's path).
func TestWithServiceWorkerAllowed_SetsRootScopeHeader(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/assets/js/chat/sw.js", nil)
	withServiceWorkerAllowed(inner).ServeHTTP(rec, req)

	if got := rec.Header().Get("Service-Worker-Allowed"); got != "/" {
		t.Fatalf("Service-Worker-Allowed header = %q, want %q", got, "/")
	}
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (inner handler must still be called)", rec.Code)
	}
}

// /assets/ showed a list of the files in the folder to anyone who opened it.
func TestAssetsDoNotListTheirFolders(t *testing.T) {
	folder := t.TempDir()
	for name, content := range map[string]string{"js/app.js": "script", "css/secret-name.css": "style", "docs/index.html": "the docs"} {
		file := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	assets := assetsHandler(folder)
	for address, want := range map[string]struct {
		status int
		body   string
	}{
		"/assets/js/app.js":     {http.StatusOK, "script"},
		"/assets/docs/":         {http.StatusOK, "the docs"}, // a folder with a page of its own
		"/assets/":              {http.StatusNotFound, "404 page not found\n"},
		"/assets/css/":          {http.StatusNotFound, "404 page not found\n"},
		"/assets/css":           {http.StatusNotFound, "404 page not found\n"},
		"/assets/nothing.css":   {http.StatusNotFound, "404 page not found\n"},
		"/assets/js/app.js/../": {http.StatusNotFound, "404 page not found\n"},
	} {
		recorder := httptest.NewRecorder()
		assets.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, address, nil))
		if recorder.Code != want.status || recorder.Body.String() != want.body {
			t.Errorf("%s: %d %q, want %d %q", address, recorder.Code, recorder.Body, want.status, want.body)
		}
	}
}
