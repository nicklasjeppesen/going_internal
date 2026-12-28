package drivers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/nicklasjeppesen/going_internal/super/constants"
	types "github.com/nicklasjeppesen/going_internal/super/db/types"
	"github.com/nicklasjeppesen/going_internal/super/util"

	_ "github.com/lib/pq" // registers the driver, also for the art CLI
)

// Postgress driver

type PostgresDB struct {
	Conditions       []string
	Params           []any
	IsWhere          bool
	table            string
	withLimit        bool
	limit            int
	shouldOrderBy    bool     // Determine if the records shall be order by a column
	orderBy          []string // What column shall be
	offSet           int
	withOffSet       bool
	lockClause       string
	readError        error // why the last Get_ or First_ failed
	ctx              context.Context
	connectionString string
}

func CreatePostgresDBCustom(ctx context.Context, ConnectionString string) types.DBCreator {
	return types.DBCreator{
		Driver:           &PostgresDB{ctx: ctx, connectionString: ConnectionString},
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
		Driver:           &PostgresDB{ctx: ctx, connectionString: ConnectionString},
		ConnectionString: ConnectionString,
	}
}

func (parent *PostgresDB) Clone() types.IDrivers {
	return &PostgresDB{ctx: parent.ctx, connectionString: parent.connectionString}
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
	parent.readError = nil

	var query = parent.querySelectMaker(columns)

	rows, err := _db.QueryContext(parent.ctx, query, parent.Params...)
	if err != nil {
		log.Printf("Postgres query failed: %v (%s)", err, query)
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
			log.Printf("Postgres scan failed: %v (%s)", err, query)
			parent.readError = fmt.Errorf("select from %s: %w", parent.table, err)
			return nil
		}
		mylist = append(mylist, values)
	}

	// Check for error during iteration
	if err := rows.Err(); err != nil {
		log.Printf("Postgres rows failed: %v (%s)", err, query)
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

	table := parent.table
	values = allInUTC(values)

	var placeholders = make([]string, len(values))

	for index, _ := range values {
		placeholders[index] = "$" + strconv.Itoa(index+1)
	}

	query := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) %s",
		table, strings.Join(columns, ", "), strings.Join(placeholders, ", "), returning(returningValues))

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
	parent.readError = nil

	// Run SELECT query
	var query = parent.querySelectMaker(columns)
	query += " LIMIT 1"

	row := _db.QueryRowContext(parent.ctx, query, parent.Params...)
	values := make([]any, len(columns))

	for i := range values {
		values[i] = new(any) // create addressable placeholder
	}

	if err := row.Scan(values[:]...); err != nil {
		// No rows is a normal result (First returns the empty model); only
		// real errors are logged and kept.
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("Postgres query failed: %v (%s)", err, query)
			parent.readError = fmt.Errorf("select from %s: %w", parent.table, err)
		}
		return nil
	}

	return values
}

// Update
func (parent *PostgresDB) Update_(_db types.DBTX, columns []string, values []any) error {

	table := parent.table
	var placeholders = make([]string, len(values))

	var paramLenght int = len(parent.Params)
	for index, v := range columns {
		placeholders[index] = v + " = $" + strconv.Itoa(paramLenght+index+1)
	}

	query := fmt.Sprintf("UPDATE %s SET %s ",
		table, strings.Join(placeholders, ", "))

	// Combine the values
	var accumaltedValues = append(parent.Params, allInUTC(values)...)

	query = parent.queryUpdateMaker(query)
	// ExecContext, not QueryRowContext: a Row that is never scanned keeps its
	// connection checked out of the pool forever.
	if _, err := _db.ExecContext(parent.ctx, query, accumaltedValues...); err != nil {
		return fmt.Errorf("update %s: %w", table, err)
	}
	return nil
}

// Delete
func (parent *PostgresDB) Delete_(_db types.DBTX, id any) error {

	if id != nil {
		parent.Where_("id", []any{id}) // Add the ID
	}
	var query = parent.queryDeleteMaker()
	if _, err := _db.ExecContext(parent.ctx, query, parent.Params...); err != nil {
		return fmt.Errorf("delete from %s: %w", parent.table, err)
	}

	return nil
}

func (parent *PostgresDB) querySelectMaker(columns []string) string {

	keystring := strings.Join(columns, ",")
	query := fmt.Sprintf("SELECT %s FROM %s", keystring, parent.table)

	if len(parent.Conditions) > 0 {
		query += strings.Join(parent.Conditions, " ")
	}

	if parent.shouldOrderBy {
		query += " Order BY " + strings.Join(parent.orderBy, ", ")
	}

	if parent.withLimit {
		query += " Limit " + strconv.Itoa(parent.limit)
	}

	if parent.withOffSet {
		query += " OFFSET " + strconv.Itoa(parent.offSet)
	}

	if parent.lockClause != "" {
		query += " " + parent.lockClause
	}

	return query
}

func (parent *PostgresDB) queryDeleteMaker() string {

	query := fmt.Sprintf("DELETE FROM %s", parent.table)

	if len(parent.Conditions) > 0 {
		query += strings.Join(parent.Conditions, " ")
	}
	return query

}

func (parent *PostgresDB) queryUpdateMaker(query string) string {

	if len(parent.Conditions) > 0 {
		query += strings.Join(parent.Conditions, " ")
	}
	return query

}

func (parent *PostgresDB) SetTable(table string) {
	parent.table = table
}

func (parent *PostgresDB) whereClause() string {

	var clause string
	if !parent.IsWhere {
		clause = "WHERE"
		parent.IsWhere = true
	} else {
		clause = "AND"

	}
	return clause
}

func (parent *PostgresDB) Where_(column string, input []any) types.IDrivers {

	var paramNr = "$" + strconv.Itoa(len(parent.Params)+1)
	var operator string
	var value any
	if len(input) == 1 {
		operator = " = "
		value = input[0]
	} else {
		operator = input[0].(string)
		value = input[1]
	}

	var stringQuery = fmt.Sprintf(" %s %s %s "+paramNr, parent.whereClause(), column, operator)
	parent.Conditions = append(parent.Conditions, stringQuery) // Postgress require $, mysql ?
	parent.Params = append(parent.Params, inUTC(value))
	return parent
}

func (parent *PostgresDB) Or_(column string, value any) types.IDrivers {

	var paramNr = "$" + strconv.Itoa(len(parent.Params)+1)
	parent.Conditions = append(parent.Conditions, fmt.Sprintf("OR %s = "+paramNr, column))
	parent.Params = append(parent.Params, inUTC(value))
	return parent
}

func (parent *PostgresDB) WhereIn_(column string, values []any) types.IDrivers {
	if len(values) == 0 {
		// Avoid invalid SQL like "IN ()": nothing matches an empty list.
		parent.Conditions = append(parent.Conditions, fmt.Sprintf(" %s 1 = 0", parent.whereClause()))
		return parent
	}

	placeholders := make([]string, len(values))
	for i := range values {
		paramIndex := len(parent.Params) + 1 // PostgreSQL params start at $1
		placeholders[i] = fmt.Sprintf("$%d", paramIndex)
		parent.Params = append(parent.Params, inUTC(values[i]))
	}

	condition := fmt.Sprintf(" %s %s IN (%s)", parent.whereClause(), column, strings.Join(placeholders, ", "))
	parent.Conditions = append(parent.Conditions, condition)
	return parent
}

func (parent *PostgresDB) WhereNull_(column string) types.IDrivers {
	parent.Conditions = append(parent.Conditions, fmt.Sprintf(" %s %s IS NULL", parent.whereClause(), column))
	return parent
}

func (parent *PostgresDB) WhereNotNull_(column string) types.IDrivers {
	parent.Conditions = append(parent.Conditions, fmt.Sprintf(" %s %s IS NOT NULL", parent.whereClause(), column))
	return parent
}

func (parent *PostgresDB) OrderByDesc_(column string) {

	parent.shouldOrderBy = true
	parent.orderBy = append(parent.orderBy, column+" DESC")

}

func (parent *PostgresDB) OrderBy_(column string) {

	parent.shouldOrderBy = true
	parent.orderBy = append(parent.orderBy, column+" ASC")

}

func (parent *PostgresDB) LockForUpdate_() {
	parent.lockClause = "FOR UPDATE"
}

func (parent *PostgresDB) SharedLock_() {
	parent.lockClause = "FOR SHARE"
}

func (parent *PostgresDB) Limit_(max int) {
	parent.withLimit = true
	parent.limit = max
}

func (parent *PostgresDB) OffSet_(max int) {
	parent.withOffSet = true
	parent.offSet = max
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
