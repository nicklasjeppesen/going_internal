package drivers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/nicklasjeppesen/going_internal/super/constants"
	types "github.com/nicklasjeppesen/going_internal/super/db/types"
	"github.com/nicklasjeppesen/going_internal/super/logging"
	"github.com/nicklasjeppesen/going_internal/super/util"

	"github.com/mattn/go-sqlite3" // also registers the driver
)

// SQLite3 driver see for help - https://www.sqlitetutorial.net/sqlite-go/

type SQLite struct {
	statement
	readError error // why the last Get_ or First_ failed
	ctx       context.Context
	path      string // the connection string
}

func newSQLite(ctx context.Context, path string) *SQLite {
	return &SQLite{ctx: ctx, path: path, statement: statement{placeholder: "?", offSetNeedsLimit: true, longList: sqliteList}}
}

// sqliteList is a list as a JSON array.
func sqliteList(values any) (string, any) {
	encoded, _ := json.Marshal(values) // sameType leaves out what can't be
	return "IN (SELECT value FROM json_each(%s))", string(encoded)
}

func CreateSQLite(ctx context.Context) types.DBCreator {
	return CreateSQLiteCustom(ctx, util.GetEnv(constants.DB_PATH, ""))
}

func CreateSQLiteCustom(ctx context.Context, dbpath string) types.DBCreator {
	return types.DBCreator{
		Driver:           newSQLite(ctx, dbpath),
		ConnectionString: dbpath,
	}
}

func (parent *SQLite) Clone() types.IDrivers {
	return newSQLite(parent.ctx, parent.path)
}

// Open returns the shared connection pool for the database. Do not Close it.
func (parent *SQLite) Open(connectionString string) *sql.DB {
	return sharedPool("sqlite3", sqliteDSN(connectionString))
}

// sqliteDefaults are added to the connection string unless it sets them
// itself (also under the driver's alias, e.g. _journal for _journal_mode):
//   - WAL lets readers work while one writer writes, instead of failing with
//     "database is locked" under concurrent requests (Rails 8 does the same).
//     SQLite keeps -wal and -shm files next to the database in this mode.
//   - busy_timeout makes a writer wait up to 5 seconds for the write lock.
//   - txlock=immediate takes the write lock when a transaction begins, so two
//     transactions can't deadlock while upgrading from reading to writing.
var sqliteDefaults = []struct {
	key, alias, value string
}{
	{"_journal_mode", "_journal", "WAL"},
	{"_busy_timeout", "_timeout", "5000"},
	{"_txlock", "", "immediate"},
}

// sqliteDSN adds sqliteDefaults to a connection string. In-memory databases
// are left as they are.
func sqliteDSN(connectionString string) string {
	if connectionString == "" || strings.Contains(connectionString, ":memory:") || strings.Contains(connectionString, "mode=memory") {
		return connectionString
	}

	var params url.Values
	if i := strings.IndexByte(connectionString, '?'); i >= 0 {
		params, _ = url.ParseQuery(connectionString[i+1:])
	}

	var add []string
	for _, d := range sqliteDefaults {
		if params.Has(d.key) || (d.alias != "" && params.Has(d.alias)) {
			continue
		}
		add = append(add, d.key+"="+d.value)
	}
	if len(add) == 0 {
		return connectionString
	}

	separator := "?"
	if strings.Contains(connectionString, "?") {
		separator = "&"
	}
	return connectionString + separator + strings.Join(add, "&")
}

// Rebind_ is query as it is: SQLite's placeholders are ?.
func (parent *SQLite) Rebind_(query string) string {
	return query
}

// ParseTime_ reads a time stored as text. SQLite has no time type: a column
// declared TIMESTAMP, DATETIME or DATE is read as a time by the sqlite3 package,
// one declared TEXT as the text it is. Both are read the same way.
func (parent *SQLite) ParseTime_(text string) (time.Time, error) {
	return parseTime(strings.TrimSuffix(text, "Z"), sqlite3.SQLiteTimestampFormats)
}

// Actions

func (parent *SQLite) Get_(_db types.DBTX, columns []string) [][]any {
	parent.readError = parent.statementError
	if parent.statementError != nil {
		return nil
	}

	var query = parent.selectSQL(columns)
	defer logging.Query(parent.ctx, time.Now(), query)

	rows, err := _db.QueryContext(parent.ctx, query, parent.Params...)
	if err != nil {
		slog.ErrorContext(parent.ctx, "query failed", "error", err, "sql", query)
		parent.readError = fmt.Errorf("select from %s: %w", parent.table, err)
		return nil
	}
	defer rows.Close()

	var mylist [][]any

	for rows.Next() {

		values := make([]any, len(columns))
		for i := range values {
			values[i] = new(any) // create addressable placeholder
		}

		if err := rows.Scan(values[:]...); err != nil {
			slog.ErrorContext(parent.ctx, "reading a row failed", "error", err, "sql", query)
			parent.readError = fmt.Errorf("select from %s: %w", parent.table, err)
			return nil
		}
		mylist = append(mylist, values)
	}

	// Check for error during iteration
	if err := rows.Err(); err != nil {
		slog.ErrorContext(parent.ctx, "reading rows failed", "error", err, "sql", query)
		parent.readError = fmt.Errorf("select from %s: %w", parent.table, err)
		return nil
	}

	return mylist

}

// ReadError_ is why the last Get_ or First_ failed, or nil.
func (parent *SQLite) ReadError_() error {
	return parent.readError
}

func (parent *SQLite) Save_(_db types.DBTX, columns []string, values []any, returningValues []string) ([]any, error) {
	if err := parent.checkColumns(columns); err != nil {
		return nil, err
	}
	values = InUTC(values)

	var placeholders = make([]string, len(values))
	for i := range values {
		placeholders[i] = "?"
	}

	returning := returning(returningValues)
	query := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) %s",
		parent.table,
		strings.Join(columns, ", "),
		strings.Join(placeholders, ", "),
		returning,
	)

	defer logging.Query(parent.ctx, time.Now(), query)
	if len(returningValues) == 0 {
		// Without RETURNING, use Exec instead of QueryRow
		if _, err := _db.ExecContext(parent.ctx, query, values...); err != nil {
			return nil, fmt.Errorf("insert into %s: %w", parent.table, err)
		}
		return nil, nil
	}

	result := make([]any, len(returningValues))
	scanArgs := make([]any, len(returningValues))
	for i := range result {
		scanArgs[i] = &result[i]
	}

	if err := _db.QueryRowContext(parent.ctx, query, values...).Scan(scanArgs...); err != nil {
		return nil, fmt.Errorf("insert into %s: %w", parent.table, err)
	}
	return result, nil

}

func returning(returningValues []string) string {
	if len(returningValues) == 0 {
		return ""
	}
	return "RETURNING " + strings.Join(returningValues, ",")
}

// first

func (parent *SQLite) First_(_db types.DBTX, columns []string) []any {
	parent.readError = parent.statementError
	if parent.statementError != nil {
		return nil
	}

	// Run SELECT query
	var query = parent.firstSQL(columns)
	defer logging.Query(parent.ctx, time.Now(), query)

	row := _db.QueryRowContext(parent.ctx, query, parent.Params...)
	values := make([]any, len(columns))

	for i := range values {
		values[i] = new(any) // create addressable placeholder
	}

	if err := row.Scan(values[:]...); err != nil {
		// No rows is a normal result (First returns the empty model); only
		// real errors are logged and kept.
		if !errors.Is(err, sql.ErrNoRows) {
			slog.ErrorContext(parent.ctx, "query failed", "error", err, "sql", query)
			parent.readError = fmt.Errorf("select from %s: %w", parent.table, err)
		}
		return nil
	}

	return values
}

// Update_ writes columns to the rows the query matches. It is an error that wraps
// sql.ErrNoRows when there are none.
func (parent *SQLite) Update_(_db types.DBTX, columns []string, values []any) error {
	if err := errors.Join(parent.statementError, parent.checkColumns(columns)); err != nil {
		return err
	}
	query, parameters := parent.updateSQL(columns, values)
	return updateRows(parent.ctx, _db, parent.table, query, parameters)
}

// Delete_ deletes the row with id, or with nil every row the query matches.
func (parent *SQLite) Delete_(_db types.DBTX, id any) error {
	if id != nil {
		parent.Where_("id", []any{id})
	}
	if parent.statementError != nil {
		return parent.statementError
	}
	query := parent.deleteSQL()
	defer logging.Query(parent.ctx, time.Now(), query)
	if _, err := _db.ExecContext(parent.ctx, query, parent.Params...); err != nil {
		return fmt.Errorf("delete from %s: %w", parent.table, err)
	}
	return nil
}

func (parent *SQLite) Where_(column string, input []any) types.IDrivers {
	parent.where(column, input)
	return parent
}

func (parent *SQLite) Or_(column string, value any) types.IDrivers {
	parent.orWhere(column, value)
	return parent
}

func (parent *SQLite) WhereIn_(column string, values []any) types.IDrivers {
	parent.whereIn(column, values)
	return parent
}

func (parent *SQLite) WhereNull_(column string) types.IDrivers {
	parent.whereNull(column, "IS NULL")
	return parent
}

func (parent *SQLite) WhereNotNull_(column string) types.IDrivers {
	parent.whereNull(column, "IS NOT NULL")
	return parent
}

func (parent *SQLite) LockForUpdate_() {
	slog.Warn("LockForUpdate() is not supported by SQLite and has no effect.")
}

func (parent *SQLite) SharedLock_() {
	slog.Warn("SharedLock() is not supported by SQLite and has no effect.")
}

func (parent *SQLite) CreateMigrationTable() string {
	return `
		CREATE TABLE IF NOT EXISTS migrations (
			id INTEGER PRIMARY key,
			filename TEXT UNIQUE NOT NULL,
			applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			batch INTEGER NOT NULL DEFAULT 0
		);
	`
}

// Migrate runs the migrations in folder that haven't run yet.
func (parent *SQLite) Migrate(folder string) error {
	return runMigrations(parent, folder)
}

// Rollback undoes the last steps migrations, or with 0 the ones the last
// Migrate ran.
func (parent *SQLite) Rollback(folder string, steps int) error {
	return rollbackMigrations(parent, folder, steps)
}

// MigrationStatus lists the migrations and whether they have run.
func (parent *SQLite) MigrationStatus(folder string) ([]types.MigrationStatus, error) {
	return migrationStatus(parent, folder)
}

func (parent *SQLite) withMigrator(folder string, run func(*migrator) error) error {
	database, err := sql.Open("sqlite3", parent.path)
	if err != nil {
		return err
	}
	defer database.Close()
	return migrate(parent.ctx, database, parent.CreateMigrationTable(), folder, nil, run)
}
