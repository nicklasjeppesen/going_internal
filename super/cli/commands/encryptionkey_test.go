package commands

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joho/godotenv"
)

const oldKey = "MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE="

func writeEnv(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
	return path
}

func readKeys(t *testing.T, path string) []string {
	t.Helper()
	settings, err := godotenv.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	keys := strings.Split(settings["DB_ENCRYPTION_KEYS"], ",")
	for _, key := range keys {
		if decoded, err := base64.StdEncoding.DecodeString(key); err != nil || len(decoded) != 32 {
			t.Fatalf("%q is not 32 bytes in base64", key)
		}
	}
	return keys
}

func TestSetEncryptionKeyFillsAnEmptySetting(t *testing.T) {
	for name, content := range map[string]string{
		"empty":           "APP_NAME=x\nDB_ENCRYPTION_KEYS=\nLOG_LEVEL=info\n",
		"only a comment":  "APP_NAME=x\nDB_ENCRYPTION_KEYS= # a key\nLOG_LEVEL=info\n",
		"empty in quotes": "APP_NAME=x\nexport DB_ENCRYPTION_KEYS=\"\"\nLOG_LEVEL=info\n",
		"windows lines":   "APP_NAME=x\r\nDB_ENCRYPTION_KEYS=\r\nLOG_LEVEL=info\r\n",
		"missing":         "APP_NAME=x\n# DB_ENCRYPTION_KEYS=no\nLOG_LEVEL=info",
	} {
		t.Run(name, func(t *testing.T) {
			path := writeEnv(t, content)
			if err := setEncryptionKey(path, false); err != nil {
				t.Fatal(err)
			}
			if keys := readKeys(t, path); len(keys) != 1 {
				t.Errorf("got %d keys, want 1", len(keys))
			}
			settings, _ := godotenv.Read(path)
			if settings["APP_NAME"] != "x" || settings["LOG_LEVEL"] != "info" {
				t.Error("another setting was changed")
			}
			if info, _ := os.Stat(path); info.Mode().Perm() != 0o640 {
				t.Errorf("the mode became %v", info.Mode().Perm())
			}
		})
	}
}

func TestSetEncryptionKeyNeverReplacesAKey(t *testing.T) {
	content := "DB_ENCRYPTION_KEYS=" + oldKey + "\n"
	path := writeEnv(t, content)
	err := setEncryptionKey(path, false)
	if err == nil || strings.Contains(err.Error(), oldKey) {
		t.Fatalf("want an error without the key, got %v", err)
	}
	if after, _ := os.ReadFile(path); string(after) != content {
		t.Error("the file was changed")
	}
}

func TestSetEncryptionKeyRotatePutsTheNewKeyFirst(t *testing.T) {
	path := writeEnv(t, "DB_ENCRYPTION_KEYS=\nDB_ENCRYPTION_KEYS='"+oldKey+"' # the last line counts\n")
	if err := setEncryptionKey(path, true); err != nil {
		t.Fatal(err)
	}
	keys := readKeys(t, path)
	if len(keys) != 2 || keys[0] == oldKey || keys[1] != oldKey {
		t.Error("want a new key followed by the old one")
	}
}

func TestSetEncryptionKeyLeavesWhatItCannotChange(t *testing.T) {
	for name, content := range map[string]string{
		"key that can't be used": "DB_ENCRYPTION_KEYS=secret\n",
		"broken quotes":          "APP_KEY=\"secret\n",
		"over several lines":     "DB_ENCRYPTION_KEYS=\"\n" + oldKey + "\nNOTE=secret\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := writeEnv(t, content)
			err := setEncryptionKey(path, true)
			if err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatalf("want an error without the content, got %v", err)
			}
			if after, _ := os.ReadFile(path); string(after) != content {
				t.Error("the file was changed")
			}
		})
	}
}

func TestSetEncryptionKeyNeedsTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if err := setEncryptionKey(path, false); err == nil {
		t.Fatal("want an error")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the file was made")
	}
}
