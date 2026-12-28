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

	_ "github.com/lib/pq" // registers the driver, also for the art CLI
)

// Postgress driver

type PostgresDB struct {
	statement
	readError        error // why the last Get_ or First_ failed
	ctx              context.Context
	connectionString string
}

func newPostgresDB(ctx context.Context, connectionString string) *PostgresDB {
	return &PostgresDB{ctx: ctx, connectionString: connectionString, statement: statement{placeholder: "$", parameterValue: inUTC}}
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
	ConnectionString := fmt.Sprintf("host=%s user=%s password=%s dbname=%s sslmode=disable", host, user, password, dbname)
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

func (parent *PostgresDB) Clone() types.IDrivers {
	return newPostgresDB(parent.ctx, parent.connectionString)
}

// Open returns the shared connection pool for the database. Do not Close it.
func (parent *PostgresDB) Open(connectionString string) *sql.DB {
	return sharedPool("postgres", postgresDSN(connectionString))
}

// Times are in UTC, both the ones Going sends (inUTC) and the ones Postgres
// makes, such as DEFAULT now() (postgresDSN). A TIMESTAMP column has no time
// zone: Postgres stores the clock's time as it is and drops the zone, and it is
// read back as UTC. Local times would be an hour or more off.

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

// inUTC is value, with a time moved to UTC. It is the same moment.
func inUTC(value any) any {
	switch moment := value.(type) {
	case time.Time:
		return moment.UTC()
	case *time.Time:
		if moment != nil {
			return moment.UTC()
		}
	case sql.NullTime:
		moment.Time = moment.Time.UTC()
		return moment
	}
	return value
}

func allInUTC(values []any) []any {
	converted := make([]any, len(values))
	for index, value := range values {
		converted[index] = inUTC(value)
	}
	return converted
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
func (parent *PostgresDB) ReadError_() error {
	return parent.readError
}

func (parent *PostgresDB) Save_(_db types.DBTX, columns []string, values []any, returningValues []string) ([]any, error) {
	if err := parent.checkColumns(columns); err != nil {
		return nil, err
	}

	table := parent.table
	values = allInUTC(values)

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
	return migrate(parent.ctx, database, parent.CreateMigrationTable(), folder, run)
}
