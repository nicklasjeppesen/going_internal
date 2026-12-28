package util

import (
	"crypto/rand"
	"errors"
	"log"
	"os"
	"strings"
	"sync"

	"github.com/nicklasjeppesen/going_internal/super/constants"
)

// ErrNoAppKey is the reason an app without an APP_KEY does not start.
var ErrNoAppKey = errors.New("APP_KEY is not set: put a random key in .env, e.g. from: openssl rand -hex 32")

// CheckAppKey returns ErrNoAppKey when APP_KEY is missing, blank or a comment.
// The line "APP_KEY= # a comment" in .env is read as the key "# a comment",
// which everyone who has seen the example file knows.
func CheckAppKey() error {
	key := strings.TrimSpace(os.Getenv(constants.APP_Key))
	if key == "" || strings.HasPrefix(key, "#") {
		return ErrNoAppKey
	}
	return nil
}

// temporaryAppKey is the key of a process without an APP_KEY.
var temporaryAppKey = sync.OnceValue(func() string {
	log.Print("WARNING: APP_KEY is not set. Using a random key, so logins and sessions stop working when the app restarts")
	return rand.Text()
})

// AppKey is the secret that login tokens and session cookies are signed with:
// APP_KEY, and never an empty key, since anyone could sign with that one.
//
// app.Start refuses to run without an APP_KEY. Code that runs without Start,
// e.g. a test, gets a random key that lasts as long as the process.
func AppKey() string {
	if CheckAppKey() != nil {
		return temporaryAppKey()
	}
	return os.Getenv(constants.APP_Key)
}
