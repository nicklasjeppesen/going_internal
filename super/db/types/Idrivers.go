package types

import (
	"database/sql"
	"time"
)

// The Concret SQL connection driver,
// This interface specified functions a SQL driver have to implement
// To be used in the system
type IDrivers interface {
	// Non terminnate function
	Open(connectionString string) *sql.DB
	Where_(column string, value []any) IDrivers
	Or_(column string, value any) IDrivers // an alternative to the condition right before it
	WhereIn_(column string, values []any) IDrivers
	WhereNull_(column string) IDrivers
	WhereNotNull_(column string) IDrivers
	BeginGroup_()      // the conditions until EndGroup_ go in parentheses
	EndGroup_(or bool) // or: as an alternative to the condition before the group
	SetTable(table string)
	SetScope_(condition string) // SQL that is added to the query's conditions, "" for none
	OrderBy_(column string)
	OrderByDesc_(column string)
	Limit_(max int)
	OffSet_(int)
	IsLimited_() bool // the query has a condition or a limit, so it isn't about the whole table
	LockForUpdate_()
	SharedLock_()

	// Clone returns a driver for the same database without any table or
	// conditions, for a query that must not inherit this one's.
	Clone() IDrivers

	// CloneQuery_ is Clone with this query's table, scope and conditions, but not
	// its ordering, limit or lock. More conditions on it don't change this one.
	CloneQuery_() IDrivers

	// Terminate functions. Database errors are returned (or, for the read
	// functions, logged with an empty result and kept for ReadError_) — never
	// fatal, so one failing query only fails its own request.
	Get_(_db DBTX, columns []string) [][]any
	Save_(_db DBTX, columns []string, values []any, returningValues []string) ([]any, error)
	First_(_db DBTX, columns []string) []any                // returning columns
	ReadError_() error                                      // why the last Get_ or First_ failed, or nil (no rows is not an error)
	Update_(_db DBTX, columns []string, values []any) error // wraps sql.ErrNoRows when no row matches
	Delete_(_db DBTX, id any) error

	// Counting with the query's conditions (ordering, limit and locks are
	// ignored). Errors are returned.
	Count_(_db DBTX) (int64, error)
	Exists_(_db DBTX) (bool, error)
	CountBy_(_db DBTX, column string) (map[any]int64, error) // column value → rows

	// Rebind_ is a raw query with its ? placeholders written as the database wants
	// them.
	Rebind_(query string) string

	// ParseTime_ reads a time from a column declared as text, in the ways the
	// database writes one. A text without a time zone is in UTC.
	ParseTime_(text string) (time.Time, error)

	// support functions
	CreateMigrationTable() string
	Migrate(scriptpath string) error
	Rollback(scriptpath string, steps int) error // steps 0: the last batch
	MigrationStatus(scriptpath string) ([]MigrationStatus, error)
}
