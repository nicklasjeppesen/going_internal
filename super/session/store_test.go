package session

import (
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gorilla/sessions"
	"github.com/nicklasjeppesen/going_internal/super/constants"
)

// Without an APP_KEY the cookie's keys were derived from an empty text, so
// anyone could make a session cookie.
func TestSessionCookieMadeWithAnEmptyAppKeyIsRejected(t *testing.T) {
	t.Setenv(constants.APP_Key, "")

	hashKey := sha256.Sum256([]byte("going-session-auth:"))
	blockKey := sha256.Sum256([]byte("going-session-encrypt:"))
	forger := sessions.NewCookieStore(hashKey[:], blockKey[:])
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	forged, _ := forger.Get(request, constants.Session_info)
	forged.Values["flash"] = "forged"
	if err := forged.Save(request, recorder); err != nil {
		t.Fatal(err)
	}

	visit := httptest.NewRequest(http.MethodGet, "/", nil)
	visit.AddCookie(recorder.Result().Cookies()[0])
	if value := Get(visit).Values["flash"]; value != nil {
		t.Fatalf("the forged cookie was accepted: %v", value)
	}
}
