package security

import (
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestHashPasswordOfAnyLength(t *testing.T) {
	passwords := map[string]string{
		"empty":                 "",
		"short":                 "correct horse",
		"72 bytes":              strings.Repeat("a", 72),
		"73 bytes":              strings.Repeat("a", 73),
		"40 letters, 80 bytes":  strings.Repeat("æ", 40),
		"longer than any limit": strings.Repeat("long password ", 1000),
	}
	for name, password := range passwords {
		t.Run(name, func(t *testing.T) {
			hash := HashPassword(password)
			if hash == "" {
				t.Fatal("the hash is empty")
			}
			if !CheckPasswordhash(password, hash) {
				t.Error("the right password was rejected")
			}
			if CheckPasswordhash(password+"x", hash) {
				t.Error("the password with one more letter was accepted")
			}
		})
	}
}

// Every byte of a long password counts, also the ones bcrypt can't see.
func TestLongPasswordsThatStartTheSameAreDifferent(t *testing.T) {
	start := strings.Repeat("a", 100)
	if CheckPasswordhash(start+"2", HashPassword(start+"1")) {
		t.Fatal("a password that differs after byte 72 was accepted")
	}
}

// Hashes made before long passwords were supported still work.
func TestHashesOfShortPasswordsAreUnchanged(t *testing.T) {
	password := strings.Repeat("a", 72)
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPasswordhash(password, string(hash)) {
		t.Fatal("a plain bcrypt hash was rejected")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(HashPassword(password)), []byte(password)); err != nil {
		t.Fatalf("the hash of a short password is not a plain bcrypt hash: %v", err)
	}
}

// Accounts created with a long password before the fix have an empty hash;
// nothing may log in to them.
func TestEmptyHashMatchesNothing(t *testing.T) {
	for _, password := range []string{"", "x", strings.Repeat("a", 100)} {
		if CheckPasswordhash(password, "") {
			t.Errorf("password %q matched an empty hash", password)
		}
	}
}
