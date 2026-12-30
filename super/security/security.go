package security

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"log"
	"net/http"
	"time"

	"github.com/nicklasjeppesen/going_internal/super/constants"

	"golang.org/x/crypto/bcrypt"
)

func GenerateToken() string {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		log.Fatal("Failed to generate token v%", err)
	}
	return base64.URLEncoding.EncodeToString(bytes)
}

// maxBcryptBytes is the longest password bcrypt can hash.
const maxBcryptBytes = 72

// HashPassword returns the bcrypt hash of password, which can have any length
// (see bcryptInput). It never returns an empty hash.
func HashPassword(password string) string {
	hash, err := bcrypt.GenerateFromPassword(bcryptInput(password), 10)
	if err != nil {
		panic("security: could not hash the password: " + err.Error())
	}
	return string(hash)
}

// CheckPasswordhash reports whether hash was made from password.
func CheckPasswordhash(password, hash string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), bcryptInput(password)) == nil
}

// bcryptInput is what bcrypt gets for a password: the password itself, or its
// SHA-256 as text when it is too long for bcrypt. Bcrypt refuses to hash more
// than 72 bytes and ignores the rest when it compares. The prefix keeps the
// SHA-256 from being the same as one leaked from another site.
func bcryptInput(password string) []byte {
	if len(password) <= maxBcryptBytes {
		return []byte(password)
	}
	sum := sha256.Sum256([]byte("going-long-password:" + password))
	return []byte(base64.StdEncoding.EncodeToString(sum[:]))
}

// dummyHash is compared against when a login names an unknown user, so the
// response takes as long as for a wrong password (no way to tell which emails
// exist from the timing).
var dummyHash = HashPassword("going-timing-equalizer")

// CheckPasswordAgainstNothing spends the same time as CheckPasswordhash.
func CheckPasswordAgainstNothing(password string) {
	CheckPasswordhash(password, dummyHash)
}

// LoginUser sets the login cookie: a JWT for the user, bound to sessionID.
// SameSite=Lax: the cookie is not sent with cross-site POST/fetch requests
// (extra protection against CSRF), but still with normal links to the app.
func LoginUser(id int64, sessionID string, w http.ResponseWriter) string {
	svc := NewJWTService()
	token, _ := svc.GenerateForSession(id, sessionID)
	http.SetCookie(w, &http.Cookie{
		Name:     constants.Auth_token,
		Value:    token,
		Path:     "/",
		Expires:  time.Now().Add(tokenLifetime),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   true,
	})
	return token
}

func Logout(w http.ResponseWriter) {

	// clear cookie:
	http.SetCookie(w, &http.Cookie{
		Name:     constants.Auth_token,
		Value:    "",
		Path:     "/",
		Expires:  time.Now().Add(-time.Hour),
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   true,
	})

	http.SetCookie(w, &http.Cookie{
		Name:     constants.Csrf_token,
		Value:    "",
		Path:     "/",
		Expires:  time.Now().Add(-time.Hour),
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteNoneMode,
		Secure:   true,
	})

}
