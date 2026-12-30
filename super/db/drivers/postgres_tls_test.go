package drivers

import (
	"context"
	"strings"
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/constants"
)

func TestPostgresTLSSettings(t *testing.T) {
	for name, test := range map[string]struct{ mode, authority, want string }{
		"nothing is set":     {"", "", "sslmode=disable"},
		"a public authority": {"verify-full", "", "sslmode=verify-full"},
		"a file":             {"verify-full", "/etc/my certs/ca.pem", "sslmode=verify-full sslrootcert='/etc/my certs/ca.pem'"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(constants.DB_SSLMODE, test.mode)
			t.Setenv(constants.DB_SSLROOTCERT, test.authority)
			if got := CreatePostgressDB(context.Background()).ConnectionString; !strings.HasSuffix(got, test.want) {
				t.Errorf("the connection string is %q, want %q at the end", got, test.want)
			}
		})
	}
}
