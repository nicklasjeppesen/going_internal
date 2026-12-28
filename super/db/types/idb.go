package types

import (
	"context"

	. "github.com/nicklasjeppesen/going_internal/super/collections"
)

// Used on the relations structs
type IDBConnection[T IRepository] interface {
	IDB[T]
	GetDriver() IDrivers
	DbConn() DBTX
}

// Combine all interfaces a for specific Application ActiveRecord (DB ORM)
type IDB[T IRepository] interface {
	IParent[T]
	IModels[T]
	IRepository
	GetCtx() context.Context
}

/*
*
* Interface for Basis SQL queries
 */
type IParent[T IRepository] interface {
	Where(string, ...any) T
	WhereIn(string, []any) T
	WhereNull(string) T
	WhereNotNull(string) T
	WhereMorph(string, ...any) T
	First() T
	With(...string) T
	Get() Collection[T]
	GetWith() []string
	OrderByDesc(column string) T
	OrderBy(column string) T
	LockForUpdate() T
	SharedLock() T
	CountBy(column string) (map[any]int64, error)
}

/*
*
* The Application models, required to have a DB function,
 */
type IModels[T IRepository] interface {
	DB(context.Context) T // return it own type again, very usefull for coping the struct
}

type IRepository interface {
	ISystemFields
	FirstNonGeneric() ISystemFields
	WhereNonGeneric(column string, value ...any) IRepository

	GetNonGeneric() []IRepository
	WhereInNonGeneric(column string, value []any) IRepository
	SaveNonGenerics() (IRepository, error)

	// Err is why the last Get or First failed, or nil.
	Err() error
}

/*
*
* The SystemFields interface for Basis methods
 */
type ISystemFields interface {
	/*
	* Get the name of the table
	 */
	GetTable() string

	Value(string) (any, error)

	SetValue(string, any) error

	Values() map[string]ValueHolder

	//Return predefined columns, id, created_at, updated_at
	Systemcolumns() []string

	SetRoutes(routes map[string]string)

	// Get the db connection
	DBConnection() DBCreator

	// Set the the Connection
	SetDBConnection(DBCreator)

	// Get a list of values that db shall return
	ReturningValues() []string

	// Get the name of a db table
	GetName() string

	//Add value a list of value to the mode, with the syskeys followed by generalKeys
	// The error names the columns that couldn't be read
	AddDBVal(keys []string, syskeys []string, values []any) error

	PrimaryKey() any

	PrimaryKeyName() string

	SetPivotsValue(key string, value any) error

	//Get All the columns by name except the system  columnns
	GetKeys() []string

	//Method for copy the model
	CopySelf() IRepository

	//Setter function for copy the model
	SetSelf(func() IRepository)

	SetRelationshipHolder(key string, value any)

	GetRelationshipHolder(key string) []any

	// SetRelationCount stores the count WithCount loaded for a relation.
	SetRelationCount(key string, n int64)

	Any() bool
}
