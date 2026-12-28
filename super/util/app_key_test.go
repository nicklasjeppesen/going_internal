package util

import (
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/constants"
)

func TestAppKeyIsTheOneFromTheEnvironment(t *testing.T) {
	t.Setenv(constants.APP_Key, "test-key")

	if err := CheckAppKey(); err != nil {
		t.Fatalf("CheckAppKey() = %v, want nil", err)
	}
	if key := AppKey(); key != "test-key" {
		t.Fatalf("AppKey() = %q, want test-key", key)
	}
}

func TestAppKeyIsNeverEmpty(t *testing.T) {
	for _, missing := range []string{"", "   ", "# used to authenticate the user"} {
		t.Setenv(constants.APP_Key, missing)

		if err := CheckAppKey(); err != ErrNoAppKey {
			t.Errorf("APP_KEY=%q: CheckAppKey() = %v, want ErrNoAppKey", missing, err)
		}
		key := AppKey()
		if len(key) < 26 {
			t.Errorf("APP_KEY=%q: AppKey() = %q, want a random key", missing, key)
		}
		if key != AppKey() {
			t.Errorf("APP_KEY=%q: the random key changed within the process", missing)
		}
	}
}
