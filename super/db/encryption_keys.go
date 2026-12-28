package db

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/nicklasjeppesen/going_internal/super/constants"
	"github.com/nicklasjeppesen/going_internal/super/util"
)

// Encryption keys.
//
// DB_ENCRYPTION_KEYS is a comma-separated list of keys, each 32 random bytes in
// base64 (openssl rand -base64 32). The first one encrypts; all of them can
// decrypt and search. To rotate, put a new key first and keep the old ones
// until every row has been saved again.
//
// A value is stored as v1:<key id>:<base64 of nonce and ciphertext>, encrypted
// with AES-256-GCM. The key id is derived from the key, so there is nothing
// else to configure. The table and column are authenticated with the value: it
// can't be decrypted after being moved to another column.

const encryptionVersion = "v1"

// encryptionKey is one key of DB_ENCRYPTION_KEYS. Encrypting and indexing use
// different keys, both derived from it.
type encryptionKey struct {
	id       string
	cipher   cipher.AEAD
	indexKey []byte
}

func newEncryptionKey(encoded string) (encryptionKey, error) {
	secret, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(secret) != 32 {
		return encryptionKey{}, errors.New("it must be 32 bytes in base64 (openssl rand -base64 32)")
	}
	derived := map[string][]byte{}
	for _, purpose := range []string{"id", "encrypt", "index"} {
		if derived[purpose], err = hkdf.Key(sha256.New, secret, nil, "going db "+purpose, 32); err != nil {
			return encryptionKey{}, err
		}
	}
	block, err := aes.NewCipher(derived["encrypt"])
	if err != nil {
		return encryptionKey{}, err
	}
	sealer, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return encryptionKey{}, err
	}
	return encryptionKey{id: hex.EncodeToString(derived["id"][:4]), cipher: sealer, indexKey: derived["index"]}, nil
}

// parsedKeys keeps the keys of the last DB_ENCRYPTION_KEYS seen, so they aren't
// derived again for every value.
var parsedKeys struct {
	sync.Mutex
	setting string
	keys    []encryptionKey
}

// encryptionKeys are the keys of DB_ENCRYPTION_KEYS, at least one. The errors
// never contain a key.
func encryptionKeys() ([]encryptionKey, error) {
	setting := util.GetEnv(constants.DB_ENCRYPTION_KEYS, "")
	if strings.TrimSpace(setting) == "" {
		return nil, fmt.Errorf("%s is not set", constants.DB_ENCRYPTION_KEYS)
	}
	parsedKeys.Lock()
	defer parsedKeys.Unlock()
	if parsedKeys.setting == setting {
		return parsedKeys.keys, nil
	}
	var keys []encryptionKey
	for index, encoded := range strings.Split(setting, ",") {
		key, err := newEncryptionKey(strings.TrimSpace(encoded))
		if err != nil {
			return nil, fmt.Errorf("key number %d in %s can't be used: %w", index+1, constants.DB_ENCRYPTION_KEYS, err)
		}
		keys = append(keys, key)
	}
	parsedKeys.setting, parsedKeys.keys = setting, keys
	return keys, nil
}

// columnContext is what a value is bound to.
func columnContext(table, column string) []byte {
	return []byte(encryptionVersion + "\x00" + table + "\x00" + column)
}

func encrypt(table, column, text string) (string, error) {
	keys, err := encryptionKeys()
	if err != nil {
		return "", err
	}
	sealed := keys[0].cipher.Seal(nil, nil, []byte(text), columnContext(table, column))
	return encryptionVersion + ":" + keys[0].id + ":" + base64.StdEncoding.EncodeToString(sealed), nil
}

func decrypt(table, column, stored string) (string, error) {
	parts := strings.Split(stored, ":")
	if len(parts) != 3 || parts[0] != encryptionVersion {
		return "", errors.New("the value is not encrypted")
	}
	keys, err := encryptionKeys()
	if err != nil {
		return "", err
	}
	for _, key := range keys {
		if key.id != parts[1] {
			continue
		}
		sealed, err := base64.StdEncoding.DecodeString(parts[2])
		if err != nil {
			return "", errors.New("the encrypted value is damaged")
		}
		text, err := key.cipher.Open(nil, nil, sealed, columnContext(table, column))
		if err != nil {
			return "", errors.New("the encrypted value is damaged or belongs to another column")
		}
		return string(text), nil
	}
	return "", fmt.Errorf("the value is encrypted with key %s, which is not in %s", parts[1], constants.DB_ENCRYPTION_KEYS)
}

// blindIndex is the text's HMAC: the same text gives the same index, and the
// text can't be found from it without the key.
func (key encryptionKey) blindIndex(table, column, text string) string {
	mac := hmac.New(sha256.New, key.indexKey)
	mac.Write(columnContext(table, column))
	mac.Write([]byte("\x00" + text))
	return hex.EncodeToString(mac.Sum(nil))
}
