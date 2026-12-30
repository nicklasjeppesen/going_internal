package drivers

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"slices"
	"testing"
	"time"

	types "github.com/nicklasjeppesen/going_internal/super/db/types"
)

func TestPostgresDriverIsRegistered(t *testing.T) {
	// The art CLI imports only this package, not super/app.
	if !slices.Contains(sql.Drivers(), "postgres") {
		t.Errorf("drivers = %v", sql.Drivers())
	}
}

func TestPostgresDSN(t *testing.T) {
	for connectionString, want := range map[string]string{
		"":                                    "timezone=UTC",
		"host=db dbname=app":                  "host=db dbname=app timezone=UTC",
		"host=db TimeZone=Europe/Berlin":      "host=db TimeZone=Europe/Berlin",
		"postgres://db/app":                   "postgres://db/app?timezone=UTC",
		"postgresql://db/app?sslmode=disable": "postgresql://db/app?sslmode=disable&timezone=UTC",
		"postgres://db/app?timezone=CET":      "postgres://db/app?timezone=CET",
	} {
		if got := postgresDSN(connectionString); got != want {
			t.Errorf("postgresDSN(%q) = %q, want %q", connectionString, got, want)
		}
	}
}

func TestPostgresPort(t *testing.T) {
	t.Setenv("DB_HOST", "db")
	t.Setenv("DB_USER", "user")
	t.Setenv("DB_PASS", "pass")
	t.Setenv("DB_DATABASE", "app")
	const rest = "host=db user=user password=pass dbname=app sslmode=disable"
	for port, want := range map[string]string{"": rest, "5433": "port=5433 " + rest} {
		t.Setenv("DB_PORT", port)
		if got := CreatePostgressDB(context.Background()).ConnectionString; got != want {
			t.Errorf("DB_PORT=%q: %q, want %q", port, got, want)
		}
	}
}

func TestPostgresPasswordIsQuoted(t *testing.T) {
	t.Setenv("DB_HOST", "db")
	t.Setenv("DB_PORT", "")
	t.Setenv("DB_USER", "user")
	t.Setenv("DB_DATABASE", "app")
	for password, want := range map[string]string{
		"":              "",
		"p=$#ss":        "p=$#ss",
		"two words":     `'two words'`,
		`it's`:          `'it\'s'`,
		`back\slash`:    `'back\\slash'`,
		`'quoted here'`: `'quoted here'`,
	} {
		t.Setenv("DB_PASS", password)
		if got := CreatePostgressDB(context.Background()).ConnectionString; got != "host=db user=user password="+want+" dbname=app sslmode=disable" {
			t.Errorf("DB_PASS=%q: %q", password, got)
		}
	}
}

func TestRebind(t *testing.T) {
	const query = "SELECT id FROM users WHERE name = ? AND age > ?"
	postgres := CreatePostgresDBCustom(context.Background(), "unused").Driver
	for _, test := range []struct {
		driver      types.IDrivers
		query, want string
	}{
		{CreateSQLiteCustom(context.Background(), "unused").Driver, query, query},
		{postgres, query, "SELECT id FROM users WHERE name = $1 AND age > $2"},
		{postgres, "SELECT id FROM users WHERE tags ? $1", "SELECT id FROM users WHERE tags ? $1"},
	} {
		if got := test.driver.Rebind_(test.query); got != test.want {
			t.Errorf("%T: %q, want %q", test.driver, got, test.want)
		}
	}
}

func TestParseTime(t *testing.T) {
	sqlite := CreateSQLiteCustom(context.Background(), "unused").Driver
	postgres := CreatePostgresDBCustom(context.Background(), "unused").Driver
	both := []types.IDrivers{sqlite, postgres}
	second := time.Date(2026, 7, 1, 13, 14, 15, 0, time.UTC)
	for _, test := range []struct {
		drivers []types.IDrivers
		text    string
		want    time.Time
	}{
		{both, "2026-07-01 13:14:15", second},
		{both, "2026-07-01T13:14:15", second},
		{both, "2026-07-01 13:14:15Z", second},
		{both, "2026-07-01T13:14:15Z", second},
		{both, "2026-07-01 15:14:15+02:00", second},
		{both, "2026-07-01T15:14:15.5+02:00", second.Add(time.Second / 2)},
		{both, "2026-07-01 13:14:15.123456", second.Add(123456 * time.Microsecond)},
		{both, "2026-07-01 13:14", second.Add(-15 * time.Second)},
		{both, "2026-07-01T13:14", second.Add(-15 * time.Second)},
		{both, "2026-07-01", time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)},
		{[]types.IDrivers{postgres}, "2026-07-01 15:14:15.5+02", second.Add(time.Second / 2)},
	} {
		for _, driver := range test.drivers {
			if got, err := driver.ParseTime_(test.text); err != nil || !got.Equal(test.want) {
				t.Errorf("%T: %q = %v, %v", driver, test.text, got, err)
			}
		}
	}
	for _, driver := range both {
		for _, text := range []string{"", "yesterday", "2026-13-01"} {
			if got, err := driver.ParseTime_(text); err == nil {
				t.Errorf("%T: %q = %v, want an error", driver, text, got)
			}
		}
	}
}

// argumentRecorder keeps the arguments of the last statement.
type argumentRecorder struct {
	types.DBTX
	arguments []any
}

func (recorder *argumentRecorder) ExecContext(_ context.Context, _ string, arguments ...any) (sql.Result, error) {
	recorder.arguments = arguments
	return driver.RowsAffected(1), nil
}

func TestPostgresSendsTimesInUTC(t *testing.T) {
	local := time.Date(2026, 7, 1, 1, 30, 0, 0, time.FixedZone("", 2*3600))
	utc := time.Date(2026, 6, 30, 23, 30, 0, 0, time.UTC)
	var noTime *time.Time

	for name, test := range map[string]struct {
		run  func(driver types.IDrivers, connection types.DBTX) error
		want []any
	}{
		"Save": {func(driver types.IDrivers, connection types.DBTX) error {
			_, err := driver.Save_(connection, []string{"a", "b", "c", "d", "e"}, []any{local, &local, noTime, "text", nil}, nil)
			return err
		}, []any{utc, utc, noTime, "text", nil}},
		"Update": {func(driver types.IDrivers, connection types.DBTX) error {
			return driver.Where_("id", []any{int64(1)}).Update_(connection, []string{"a"}, []any{sql.NullTime{Time: local, Valid: true}})
		}, []any{int64(1), sql.NullTime{Time: utc, Valid: true}}},
		"conditions": {func(driver types.IDrivers, connection types.DBTX) error {
			return driver.Where_("a", []any{"<", local}).Or_("a", local).WhereIn_("a", []any{local, local}).Delete_(connection, nil)
		}, []any{utc, utc, utc, utc}},
	} {
		connection := &argumentRecorder{}
		if err := test.run(CreatePostgresDBCustom(context.Background(), "unused").Driver, connection); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if !slices.Equal(connection.arguments, test.want) {
			t.Errorf("%s: arguments = %v, want %v", name, connection.arguments, test.want)
		}
	}
}
