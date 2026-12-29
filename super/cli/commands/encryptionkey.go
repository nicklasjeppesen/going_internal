package commands

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"strings"

	groups "github.com/nicklasjeppesen/going_internal/super/cli/groups"
	"github.com/nicklasjeppesen/going_internal/super/constants"

	"github.com/joho/godotenv"
	"github.com/spf13/cobra"
)

// envFile is the app's settings, read from the folder art runs in.
const envFile = ".env"

// encryptionKeyLine is a line that sets DB_ENCRYPTION_KEYS, without its line ending.
var encryptionKeyLine = regexp.MustCompile(`(?m)^([ \t]*(?:export[ \t]+)?)` + constants.DB_ENCRYPTION_KEYS + `[ \t]*[=:][^\r\n]*`)

// EncryptionKeyCmd puts a random key in DB_ENCRYPTION_KEYS.
var EncryptionKeyCmd = newEncryptionKeyCmd()

func newEncryptionKeyCmd() *cobra.Command {
	var rotate bool
	command := &cobra.Command{
		GroupID: groups.ProjectGroup.ID,
		Use:     "key:encryption",
		Short:   "Set DB_ENCRYPTION_KEYS in .env - ex. key:encryption --rotate",
		Long: `Put a random key in DB_ENCRYPTION_KEYS in .env, for rows with Encrypted columns.

It never replaces a key, since what is encrypted with it would be lost. With
--rotate the new key is put first, so it encrypts from now on, and the old keys
are kept to decrypt. The key is not printed.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := setEncryptionKey(envFile, rotate); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s is set in %s. Keep a copy of the key somewhere safe: without it the encrypted data is lost.\n",
				constants.DB_ENCRYPTION_KEYS, envFile)
			if rotate {
				fmt.Fprintln(cmd.OutOrStdout(), "Keep the old keys until every encrypted row has been saved again.")
			}
			return nil
		},
	}
	command.Flags().BoolVar(&rotate, "rotate", false, "add a new key in front of the ones already there")
	return command
}

// setEncryptionKey writes a new key to the settings file and leaves the rest of
// the file as it is. Its errors never contain anything from the file.
func setEncryptionKey(path string, rotate bool) error {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("there is no %s here: run art from the app's root, and copy example.env to %s first", path, path)
	}
	if err != nil {
		return err
	}
	settings, err := godotenv.UnmarshalBytes(content)
	if err != nil {
		// godotenv's error quotes the line, which can hold a secret.
		return fmt.Errorf("%s can't be read: check its quotes and names", path)
	}

	secret := make([]byte, 32)
	rand.Read(secret) // never fails
	keys := base64.StdEncoding.EncodeToString(secret)

	current := strings.TrimSpace(settings[constants.DB_ENCRYPTION_KEYS])
	// "DB_ENCRYPTION_KEYS= # a comment" is read as the value "# a comment".
	if current != "" && !strings.HasPrefix(current, "#") {
		if !rotate {
			return fmt.Errorf("%s already has a key, and nothing was changed. Use --rotate to add a new one and keep the old", constants.DB_ENCRYPTION_KEYS)
		}
		for index, key := range strings.Split(current, ",") {
			decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(key))
			if err != nil || len(decoded) != 32 {
				return fmt.Errorf("key number %d in %s is not 32 bytes in base64, and nothing was changed", index+1, constants.DB_ENCRYPTION_KEYS)
			}
		}
		keys += "," + current
	}

	updated := withEncryptionKeys(string(content), keys)

	// Read it back before writing: a line in an unusual form must not cost the
	// app a key or another setting.
	settings[constants.DB_ENCRYPTION_KEYS] = keys
	written, err := godotenv.Unmarshal(updated)
	if err != nil || !maps.Equal(written, settings) {
		return fmt.Errorf("%s in %s is written in a way art can't change, and nothing was changed", constants.DB_ENCRYPTION_KEYS, path)
	}
	return os.WriteFile(path, []byte(updated), 0o600) // an existing file keeps its mode
}

// withEncryptionKeys sets the keys on the last line that has them, which is the
// one that counts, or on a new line at the end.
func withEncryptionKeys(content, keys string) string {
	lines := encryptionKeyLine.FindAllStringSubmatchIndex(content, -1)
	if len(lines) == 0 {
		if content != "" && !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		return content + constants.DB_ENCRYPTION_KEYS + "=" + keys + "\n"
	}
	line := lines[len(lines)-1]
	prefix := content[line[2]:line[3]]
	return content[:line[0]] + prefix + constants.DB_ENCRYPTION_KEYS + "=" + keys + content[line[1]:]
}
