package drivers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/nicklasjeppesen/going_internal/super/constants"
	types "github.com/nicklasjeppesen/going_internal/super/db/types"
	"github.com/nicklasjeppesen/going_internal/super/logging"
	"github.com/nicklasjeppesen/going_internal/super/util"

	"github.com/lib/pq" // also registers the driver, for the art CLI too
)

// Postgress driver

type PostgresDB struct {
	statement
	readError        error // why the last Get_ or First_ failed
	ctx              context.Context
	connectionString string
}

func newPostgresDB(ctx context.Context, connectionString string) *PostgresDB {
	return &PostgresDB{ctx: ctx, connectionString: connectionString, statement: statement{placeholder: "$", longList: postgresList}}
}

// postgresList is a list as an array, which gets the column's type.
func postgresList(values any) (string, any) {
	return "= ANY(%s)", pq.Array(values)
}

func CreatePostgresDBCustom(ctx context.Context, ConnectionString string) types.DBCreator {
	return types.DBCreator{
		Driver:           newPostgresDB(ctx, ConnectionString),
		ConnectionString: ConnectionString,
	}
}

func CreatePostgressDB(ctx context.Context) types.DBCreator {
	var host = util.GetEnv(constants.DB_HOST, "")
	var user = util.GetEnv(constants.DB_USER, "")
	var password = util.GetEnv(constants.DB_PASS, "")
	var dbname = util.GetEnv(constants.DB_DATABASE, "")
	ConnectionString := fmt.Sprintf("host=%s user=%s password=%s dbname=%s sslmode=%s", host, quoted(user), quoted(password), quoted(dbname),
		quoted(util.GetEnv(constants.DB_SSLMODE, "disable")))
	if authority := util.GetEnv(constants.DB_SSLROOTCERT, ""); authority != "" {
		ConnectionString += " sslrootcert=" + quoted(authority)
	}
	if port := util.GetEnv(constants.DB_PORT, ""); port != "" {
		// First, so it doesn't replace a port written in DB_HOST ("db port=5433"),
		// which was the way to choose one when DB_PORT wasn't read.
		ConnectionString = "port=" + port + " " + ConnectionString
	}
	return types.DBCreator{
		Driver:           newPostgresDB(ctx, ConnectionString),
		ConnectionString: ConnectionString,
	}
}

// quoted is a value in a connection string, in quotes when it needs them: a
// password with a space would end at the space. One that is written with quotes
// in the env file already is left as it is.
func quoted(value string) string {
	isQuoted := len(value) > 1 && strings.HasPrefix(value, "'") && strings.HasSuffix(value, "'")
	if isQuoted || !strings.ContainsAny(value, " \t\n\r\v\f'\\") {
		return value
	}
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(value) + "'"
}

func (parent *PostgresDB) Clone() types.IDrivers {
	return newPostgresDB(parent.ctx, parent.connectionString)
}

func (parent *PostgresDB) CloneQuery_() types.IDrivers {
	copied := newPostgresDB(parent.ctx, parent.connectionString)
	copied.statement = conditionsOnly(parent.statement)
	return copied
}

// Open returns the shared connection pool for the database. Do not Close it.
func (parent *PostgresDB) Open(connectionString string) *sql.DB {
	return sharedPool("postgres", postgresDSN(connectionString))
}

// postgresDSN makes the connection's time zone UTC, unless the connection
// string chooses one.
func postgresDSN(connectionString string) string {
	if strings.Contains(strings.ToLower(connectionString), "timezone") {
		return connectionString
	}
	if strings.HasPrefix(connectionString, "postgres://") || strings.HasPrefix(connectionString, "postgresql://") {
		if strings.Contains(connectionString, "?") {
			return connectionString + "&timezone=UTC"
		}
		return connectionString + "?timezone=UTC"
	}
	return strings.TrimSpace(connectionString + " timezone=UTC")
}

// Rebind_ turns the ? placeholders of query into $1, $2, …. A query that has $1
// already is left as it is: a ? in it is an operator.
func (parent *PostgresDB) Rebind_(query string) string {
	if strings.Contains(query, "$1") {
		return query
	}
	var rebound strings.Builder
	number := 0
	for _, character := range query {
		if character == '?' {
			number++
			rebound.WriteString("$" + strconv.Itoa(number))
			continue
		}
		rebound.WriteRune(character)
	}
	return rebound.String()
}

// postgresTimes are how a time is written in a TEXT column: by Postgres itself,
// whose time zones can be only hours (+00), and in ISO 8601.
var postgresTimes = []string{
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999Z07",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04",
	"2006-01-02T15:04",
	"2006-01-02",
}

// ParseTime_ reads a time from a TEXT column. Those in a TIMESTAMP column are
// read as times by the pq package.
func (parent *PostgresDB) ParseTime_(text string) (time.Time, error) {
	return parseTime(text, postgresTimes)
}

// Actions

func (parent *PostgresDB) Get_(_db types.DBTX, columns []string) [][]any {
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

		values := scanTargets(len(columns))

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
func (parent *PostgresDB) ReadError_() error {
	return parent.readError
}

func (parent *PostgresDB) Save_(_db types.DBTX, columns []string, values []any, returningValues []string) ([]any, error) {
	if err := parent.checkColumns(columns); err != nil {
		return nil, err
	}

	table := parent.table
	values = InUTC(values)

	var placeholders = make([]string, len(values))

	for index, _ := range values {
		placeholders[index] = "$" + strconv.Itoa(index+1)
	}

	query := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) %s",
		table, strings.Join(columns, ", "), strings.Join(placeholders, ", "), returning(returningValues))

	defer logging.Query(parent.ctx, time.Now(), query)
	if len(returningValues) == 0 {
		if _, err := _db.ExecContext(parent.ctx, query, values...); err != nil {
			return nil, fmt.Errorf("insert into %s: %w", table, err)
		}
		return nil, nil
	}

	result := make([]any, len(returningValues))
	scanArgs := make([]any, len(returningValues))
	for i := range result {
		scanArgs[i] = &result[i]
	}

	if err := _db.QueryRowContext(parent.ctx, query, values...).Scan(scanArgs...); err != nil {
		return nil, fmt.Errorf("insert into %s: %w", table, err)
	}
	return result, nil

}

// first

func (parent *PostgresDB) First_(_db types.DBTX, columns []string) []any {
	parent.readError = parent.statementError
	if parent.statementError != nil {
		return nil
	}

	// Run SELECT query
	var query = parent.firstSQL(columns)
	defer logging.Query(parent.ctx, time.Now(), query)

	row := _db.QueryRowContext(parent.ctx, query, parent.Params...)
	values := scanTargets(len(columns))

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
func (parent *PostgresDB) Update_(_db types.DBTX, columns []string, values []any) error {
	if err := errors.Join(parent.statementError, parent.checkColumns(columns)); err != nil {
		return err
	}
	query, parameters := parent.updateSQL(columns, values)
	return updateRows(parent.ctx, _db, parent.table, query, parameters)
}

// Delete_ deletes the row with id, or with nil every row the query matches.
func (parent *PostgresDB) Delete_(_db types.DBTX, id any) error {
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

func (parent *PostgresDB) Where_(column string, input []any) types.IDrivers {
	parent.where(column, input)
	return parent
}

func (parent *PostgresDB) Or_(column string, value any) types.IDrivers {
	parent.orWhere(column, value)
	return parent
}

func (parent *PostgresDB) WhereIn_(column string, values []any) types.IDrivers {
	parent.whereIn(column, values)
	return parent
}

func (parent *PostgresDB) WhereNull_(column string) types.IDrivers {
	parent.whereNull(column, "IS NULL")
	return parent
}

func (parent *PostgresDB) WhereNotNull_(column string) types.IDrivers {
	parent.whereNull(column, "IS NOT NULL")
	return parent
}

func (parent *PostgresDB) LockForUpdate_() {
	parent.lockClause = "FOR UPDATE"
}

func (parent *PostgresDB) SharedLock_() {
	parent.lockClause = "FOR SHARE"
}

func (parent *PostgresDB) CreateMigrationTable() string {
	return `
		CREATE TABLE IF NOT EXISTS migrations (
			id SERIAL PRIMARY KEY,
			filename TEXT UNIQUE NOT NULL,
			applied_at TIMESTAMP NOT NULL DEFAULT now(),
			batch INTEGER NOT NULL DEFAULT 0
		);
	`
}

// Migrate runs the migrations in folder that haven't run yet.
func (parent *PostgresDB) Migrate(folder string) error {
	return runMigrations(parent, folder)
}

// Rollback undoes the last steps migrations, or with 0 the ones the last
// Migrate ran.
func (parent *PostgresDB) Rollback(folder string, steps int) error {
	return rollbackMigrations(parent, folder, steps)
}

// MigrationStatus lists the migrations and whether they have run.
func (parent *PostgresDB) MigrationStatus(folder string) ([]types.MigrationStatus, error) {
	return migrationStatus(parent, folder)
}

func (parent *PostgresDB) withMigrator(folder string, run func(*migrator) error) error {
	database := parent.Open(parent.connectionString) // shared pool, not closed
	return migrate(parent.ctx, database, parent.CreateMigrationTable(), folder, lockMigrations, run)
}

// migrationLock is the number of the lock that the one who migrates holds.
const migrationLock = 7031415926

// lockMigrations waits until nobody else migrates the database, such as another
// server that is being deployed at the same time, and returns what unlocks it.
//
// It asks again and again instead of waiting in the database: a statement that
// waits there would stop a CREATE INDEX CONCURRENTLY in the other's migration,
// and then they would wait for each other.
func lockMigrations(ctx context.Context, connection *sql.Conn) (unlock func(), err error) {
	for isWaiting := false; ; isWaiting = true {
		var isLocked bool
		if err := connection.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", migrationLock).Scan(&isLocked); err != nil {
			return nil, err
		}
		if isLocked {
			return func() {
				_, _ = connection.ExecContext(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", migrationLock)
			}, nil
		}
		if !isWaiting {
			fmt.Println("Waiting for another migration to finish")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
