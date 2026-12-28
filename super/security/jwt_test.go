package security

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/nicklasjeppesen/going_internal/super/constants"
)

func TestTokenCarriesSessionID(t *testing.T) {
	t.Setenv(constants.APP_Key, "test-key-0123456789abcdef0123456")
	svc := NewJWTService()

	token, err := svc.GenerateForSession(42, "session-abc")
	if err != nil {
		t.Fatal(err)
	}
	_, claims, err := svc.Verify(token)
	if err != nil {
		t.Fatal(err)
	}
	if claims.Subject != "42" || claims.SessionID != "session-abc" {
		t.Fatalf("claims = %q / %q, want 42 / session-abc", claims.Subject, claims.SessionID)
	}

	// A token signed with another key is rejected
	other := &JWTService{secret: []byte("another-key")}
	if _, _, err := other.Verify(token); err == nil {
		t.Fatal("token verified with the wrong key")
	}
}

// Without an APP_KEY tokens were signed with an empty key, so anyone could
// make one.
func TestTokenSignedWithAnEmptyKeyIsRejected(t *testing.T) {
	t.Setenv(constants.APP_Key, "")

	forged, err := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: "1", ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
	}).SignedString([]byte(""))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := NewJWTService().Verify(forged); err == nil {
		t.Fatal("a token signed with an empty key was accepted")
	}

	// The app's own tokens work as long as the process runs.
	token, err := NewJWTService().Generate(1)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := NewJWTService().Verify(token); err != nil {
		t.Fatalf("the app's own token was rejected: %v", err)
	}
}

func TestJWTServiceWithoutKeyDoesNothing(t *testing.T) {
	if _, err := new(JWTService).Generate(1); err == nil {
		t.Error("Generate signed with an empty key")
	}
	if _, _, err := new(JWTService).Verify("x.y.z"); err != errNoSecret {
		t.Errorf("Verify error = %v, want errNoSecret", err)
	}
}
