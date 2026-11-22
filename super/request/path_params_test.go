package request

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// workspaceID is a named integer type, as an app might use for its ids.
type workspaceID int64

// Path values reach a handler's integer parameters in order, whatever the
// integer type: int, int64, a named int64 type and unsigned types.
func TestCallUnknownFuncIntegerTypes(t *testing.T) {
	var gotWorkspace workspaceID
	var gotID int64
	var gotPage int
	var gotSize uint32
	handler := func(_ http.ResponseWriter, workspace workspaceID, id int64, page int, size uint32) {
		gotWorkspace, gotID, gotPage, gotSize = workspace, id, page, size
	}
	rec := httptest.NewRecorder()
	CallUnknownFunc(handler, []string{"4", "9007199254740993", "2", "40"}, rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || gotWorkspace != 4 || gotID != 9007199254740993 || gotPage != 2 || gotSize != 40 {
		t.Fatalf("status %d, got workspace %d, id %d, page %d, size %d", rec.Code, gotWorkspace, gotID, gotPage, gotSize)
	}
}

// A path value that isn't a number, doesn't fit the type, or is negative for
// an unsigned type answers 400, and the handler isn't called.
func TestCallUnknownFuncBadIntegers(t *testing.T) {
	called := false
	int8Handler := func(_ http.ResponseWriter, value int8) { called = true }
	uintHandler := func(_ http.ResponseWriter, value uint) { called = true }
	int64Handler := func(_ http.ResponseWriter, value int64) { called = true }
	cases := []struct {
		name    string
		handler any
		arg     string
	}{
		{"not a number", int64Handler, "abc"},
		{"too big for int8", int8Handler, "300"},
		{"negative uint", uintHandler, "-1"},
	}
	for _, c := range cases {
		called = false
		rec := httptest.NewRecorder()
		CallUnknownFunc(c.handler, []string{c.arg}, rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusBadRequest || called {
			t.Errorf("%s: status %d, called %v; want 400 and not called", c.name, rec.Code, called)
		}
	}
}
