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
