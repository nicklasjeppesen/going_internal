package db

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	types "github.com/nicklasjeppesen/going_internal/super/db/types"
	"github.com/nicklasjeppesen/going_internal/super/util"
)

// The base struct for all models.
// Responsible for providing basis funtionality to any model struct defined later
type SystemFields struct {
	Id                  int64            `json:"id"`
	Updated_at          time.Time        `json:"updated_at"`
	Created_at          time.Time        `json:"created_at"`
	Table               string           `hidden:"true"`          // table name
	Name                string           `hidden:"true"`          // the name of the model, used for relations
	RelationshipsHolder map[string][]any `hidden:"true" json:"-"` //
	RelationCounts      map[string]int64 `hidden:"true" json:"-"` // counts loaded with WithCount, by relation name

	// key: column name
	// value: pointer to model property
	// column mapping between db column name and model property : map[string]any
	Columns   types.Columns            `hidden:"true"`
	Pivots    map[string]any           `json:"pivots"` // pivots map, over values in a many to many relationship
	Routes    map[string]string        `json:"routes"` // routes the the model
	dbCreator types.DBCreator          `json:"-"`      // set with SetDBConnection, or else the connector's
	connector connector                `json:"-"`
	self      func() types.IRepository `json:"-"`

	// storedRow is what the row is known to hold, or nil when the model wasn't
	// loaded or saved (see loaded_columns.go).
	storedRow *storedRow
}

func (dbsys *SystemFields) RelationsToJson() map[string]any {
	return util.MapToJson(dbsys.RelationshipsHolder)
}

// SetRelationshipHolder sets what the relation key has loaded. It replaces what
// was there, so loading a relation again shows the rows as they are now; nil
// forgets it.
func (dbsys *SystemFields) SetRelationshipHolder(key string, value any) {
	if value == nil {
		delete(dbsys.RelationshipsHolder, key)
		return
	}
	if dbsys.RelationshipsHolder == nil {
		dbsys.RelationshipsHolder = map[string][]any{}
	}
	dbsys.RelationshipsHolder[key] = []any{value}
}

func (dbsys *SystemFields) GetRelationshipHolder(key string) []any {
	if val, ok := dbsys.RelationshipsHolder[key]; ok {
		return val
	}
	return []any{}
}

// SetRelationCount stores the count WithCount loaded for the relation key.
func (dbsys *SystemFields) SetRelationCount(key string, n int64) {
	if dbsys.RelationCounts == nil {
		dbsys.RelationCounts = map[string]int64{}
	}
	dbsys.RelationCounts[key] = n
}

// RelationCount is the number of related rows of the relation name (the
// relation method's name, e.g. "Comments"), loaded with WithCount. It is 0
// when the row has none, and also when WithCount wasn't asked for name.
func (dbsys *SystemFields) RelationCount(name string) int64 {
	return dbsys.RelationCounts[name]
}

// The setter function for set the function to copy the model
func (dbsys *SystemFields) SetSelf(a func() types.IRepository) {
	dbsys.self = a
}

// Allow the function to return it child type, even it dont know it.
func (dbsys *SystemFields) CopySelf() types.IRepository {
	if dbsys.self == nil && dbsys.connector != nil {
		return dbsys.connector.copySelf()
	}
	return dbsys.self()
}

func (dbsys *SystemFields) PrimaryKey() any {
	if _, own := dbsys.Columns["id"]; !own {
		if dbsys.Id == 0 {
			return nil
		}
		return dbsys.Id
	}
	key, _ := dbsys.Value(dbsys.PrimaryKeyName())
	return key
}

func (dbsys *SystemFields) PrimaryKeyName() string {
	return "id" // in feature, this could change
}

// checkValue finds the holder for one column: a custom column first, then a
// system column. It builds only that one holder instead of the full maps.
func (dbsys *SystemFields) checkValue(key string) (types.ValueHolder, error) {
	if _, ok := dbsys.Columns[key]; ok {
		return dbsys.valueHolder(dbsys.mapping(key)), nil
	}
	if val, ok := dbsys.systemHolder(key); ok {
		return val, nil
	}
	return types.ValueHolder{}, errUnknownKey
}

var errUnknownKey = errors.New("key does not exists")

// look for a a given value first for system, then for Custom defined value
func (dbsys *SystemFields) Value(key string) (any, error) {
	if _, ok := dbsys.Columns[key]; ok {
		mapped := dbsys.mapping(key)
		if cast, ok := mapped.(Cast); ok {
			return cast.ToDatabase()
		}
		return readProperty(mapped), nil
	}
	if val, ok := dbsys.systemHolder(key); ok {
		return val.Getter(), nil
	}
	return nil, errUnknownKey
}

// look for a a given value first for system, then for Custom defined value
func (dbsys *SystemFields) Values() map[string]types.ValueHolder {
	systemvalues := dbsys.SystemMapper().ValueHolder
	customValues := dbsys.DBSetUp().ValueHolder

	for key, val := range customValues {
		systemvalues[key] = val
	}
	return systemvalues

}

// SetValue sets the property of the column key, converting value to its type.
// It is an error when there is no such column or value doesn't fit.
func (dbsys *SystemFields) SetValue(key string, value any) error {
	if _, ok := dbsys.Columns[key]; ok {
		return dbsys.setProperty(dbsys.mapping(key), value)
	}
	if property := dbsys.systemProperty(key); property != nil {
		return dbsys.setProperty(property, value)
	}
	return errors.New("key does not exists")
}

// systemProperty points at the property of a system column.
func (dbsys *SystemFields) systemProperty(key string) any {
	switch key {
	case "id":
		return &dbsys.Id
	case "created_at":
		return &dbsys.Created_at
	case "updated_at":
		return &dbsys.Updated_at
	}
	return nil
}

// Check if a given value
func (dbsys *SystemFields) SetPivotsValue(key string, value any) error {

	if val, err := dbsys.checkValue("pivots"); err == nil {
		val.SetterMap(key, value)
		return nil
	} else {
		return err
	}
}

// Get current model name, for the conventions
func (dbsys *SystemFields) GetName() string {

	if dbsys.Name != "" {
		return dbsys.Name
	}
	word := dbsys.Table
	lower := strings.ToLower(word)

	// companies -> company
	if strings.HasSuffix(lower, "ies") && len(word) > 3 {
		return word[:len(word)-3] + "y"
	}

	// boxes -> box, classes -> class
	if strings.HasSuffix(lower, "es") {
		return word[:len(word)-2]
	}

	// columns -> column
	if strings.HasSuffix(lower, "s") {
		return word[:len(word)-1]
	}
	return word
}

// Return the the table name
func (dbsys SystemFields) GetTable() string {
	return dbsys.Table
}

// Check if the db query end with a result
func (dbsys *SystemFields) Any() bool {
	return dbsys.Id != 0
}

// Check if the struct is empty
func (dbsys *SystemFields) IsEmpty() bool {
	return dbsys.Id == 0
}

// Function for setting the table in the relation struct, so the struct knows the related table and the relation table
// ex. in the user struct, then the user table is set for them all
func (dbsys *SystemFields) CreateRelationShip(relationshipHolder types.IRelationships) types.IRelationships {
	return relationshipHolder
}

// Get the columns of the model except from the system cols
func (dbsys *SystemFields) GetKeys() []string {
	var keys = make([]string, 0, len(dbsys.Columns))
	for key := range dbsys.Columns {
		keys = append(keys, key)
	}
	slices.Sort(keys) // the same query gets the same SQL, so its statement can be used again
	return keys
}

// Data getter and setter for the default columns
var systemKeys = []string{"id", "created_at", "updated_at", "pivots"}

func (dbsys *SystemFields) SystemMapper() types.DBMapper {
	var holder = make(map[string]types.ValueHolder, len(systemKeys))
	for _, key := range systemKeys {
		holder[key], _ = dbsys.systemHolder(key)
	}
	return types.DBMapper{ValueHolder: holder}
}

// systemHolder returns the getter/setter for one system column.
func (dbsys *SystemFields) systemHolder(key string) (types.ValueHolder, bool) {
	switch key {
	case "id":
		return types.ValueHolder{Getter: func() any {
			if IsDefaultGeneric(dbsys.Id) {
				return nil
			} else {
				return dbsys.Id
			}
		}, Setter: dbsys.valueHolder(&dbsys.Id).Setter}, true
	case "created_at":
		return types.ValueHolder{Getter: func() any { return dbsys.Created_at }, Setter: dbsys.valueHolder(&dbsys.Created_at).Setter}, true
	case "updated_at":
		return types.ValueHolder{Getter: func() any { return dbsys.Updated_at }, Setter: dbsys.valueHolder(&dbsys.Updated_at).Setter}, true
	case "pivots":
		return types.ValueHolder{Getter: func() any { return dbsys.Pivots }, SetterMap: func(key string, value any) {
			if dbsys.Pivots == nil {
				dbsys.Pivots = map[string]any{}
			}
			dbsys.Pivots[key] = value
		}}, true
	}
	return types.ValueHolder{}, false
}

// Check if unknown type, is equal to its default value (kind of nil)
func IsDefaultGeneric[T comparable](v T) bool {
	var zero T
	return v == zero
}

// Return default system columns
func (dbsys *SystemFields) Systemcolumns() []string {
	return []string{"id", "created_at", "updated_at"}
}

// Return a list of returning column value from a Save, or update query
func (dbsys *SystemFields) ReturningValues() []string {
	return dbsys.Systemcolumns()
}

// A model can return with possible actions/routes, very usefull for API calls
func (dbsys *SystemFields) SetRoutes(routes map[string]string) {
	dbsys.Routes = routes
}

// Search for a value in systemholder and DBsetup
func (parent *SystemFields) GetValueholderValue(holder types.ISystemFields, key string) any {
	if value, ok := holder.Value(key); ok != nil {
		return value
	}
	return nil
}

// Set value
func (dbsys *SystemFields) SetValueholderValue(key string, value any) error {

	if _, ok := dbsys.SystemMapper().ValueHolder[key]; ok {
		dbsys.SystemMapper().ValueHolder[key].Setter(value)
	} else if _, ok := dbsys.DBSetUp().ValueHolder[key]; ok {
		dbsys.DBSetUp().ValueHolder[key].Setter(value)
	} else {
		return errors.New("key does not exists")
	}
	return nil
}

// Return the default DB connnection based on the env file
// Maybe this should be removed to factory in Driver
func (dbsys *SystemFields) DBConnection() types.DBCreator {
	if dbsys.dbCreator.Driver == nil && dbsys.connector != nil {
		return dbsys.connector.connection()
	}
	return dbsys.dbCreator
}

// connector makes the model's connection when it is needed: its ParentDB.
type connector interface {
	connection() types.DBCreator
	copySelf() types.IRepository
}

func (dbsys *SystemFields) setConnector(connector connector) {
	dbsys.dbCreator, dbsys.connector = types.DBCreator{}, connector
}

// Return the default DB connnection based on the env file
// Maybe this should be removed to factory in Driver
func (dbsys *SystemFields) SetDBConnection(creator types.DBCreator) {
	dbsys.dbCreator = creator
}

// Add Value from a DB select to the model. The error names the columns that
// couldn't be read; the rest of the row is loaded.
func (dbsys *SystemFields) AddDBVal(keys []string, syskeys []string, values []any) error {
	if len(values) == 0 {
		return nil
	}
	row := &storedRow{keys: keys, values: values}
	var readErrors []error
	for index, key := range keys {
		var value = *(values[index].(*any))
		mapped := dbsys.mapping(key)
		if index < 64 && readAsIs(mapped, value) {
			row.asRead |= 1 << index
			continue
		}
		readError := dbsys.setProperty(mapped, value)
		if readError != nil {
			readErrors = append(readErrors, fmt.Errorf("read %s.%s: %w", dbsys.Table, key, readError))
		}
		if stored, ok := dbsys.storedAs(key, value, readError); ok {
			row.columns = append(row.columns, namedColumn{key, stored})
		}
	}
	for index, key := range syskeys {
		if dbsys.setSystemColumn(key, *(values[len(keys)+index].(*any))) {
			continue
		}
		if err := dbsys.setProperty(dbsys.systemProperty(key), *(values[len(keys)+index].(*any))); err != nil {
			readErrors = append(readErrors, fmt.Errorf("read %s.%s: %w", dbsys.Table, key, err))
		}
	}
	row.id = dbsys.PrimaryKey()
	dbsys.storedRow = row
	return errors.Join(readErrors...)
}

// Creating the DBMapper for setting and getting columns value
func (dbsys *SystemFields) DBSetUp() types.DBMapper {
	var DBMapper = map[string]types.ValueHolder{}
	for columnName := range dbsys.Columns {
		DBMapper[columnName] = dbsys.valueHolder(dbsys.mapping(columnName))
	}
	return types.DBMapper{ValueHolder: DBMapper}
}

// Responsible for creating a Valueholder,
// Valueholder gives a getter and a setter to a struct value
func (dbsys *SystemFields) valueHolder(ptr any) types.ValueHolder {
	return types.ValueHolder{
		Getter: func() any { return readProperty(ptr) },
		Setter: func(val any) {
			if err := dbsys.setProperty(ptr, val); err != nil {
				panic(fmt.Sprintf("db: %v", err))
			}
		},
	}
}

// readProperty is the value of the property that ptr points at, or is a cast of.
func readProperty(ptr any) any {
	switch p := ptr.(type) {
	case Cast:
		value, _ := p.ToDatabase()
		return value
	case *string:
		return *p
	case *int64:
		return *p
	case int64:
		return p
	case *float64:
		return *p
	case float64:
		return p
	case *bool:
		return *p
	case *time.Time:
		return *p
	default:
		return p
	}
}

// setSystemColumn sets a system column when value has the type it always has.
func (dbsys *SystemFields) setSystemColumn(key string, value any) bool {
	ok := false
	switch key {
	case "id":
		var id int64
		if id, ok = value.(int64); ok {
			dbsys.Id = id
		}
	case "created_at":
		var moment time.Time
		if moment, ok = value.(time.Time); ok {
			dbsys.Created_at = moment
		}
	case "updated_at":
		var moment time.Time
		if moment, ok = value.(time.Time); ok {
			dbsys.Updated_at = moment
		}
	}
	return ok
}

// readAsIs sets the property when it has the type the database gave. Then what
// it is written as is value itself.
func readAsIs(ptr any, value any) bool {
	switch p := ptr.(type) {
	case *string:
		if text, ok := value.(string); ok {
			*p = text
			return true
		}
	case *int64:
		if number, ok := value.(int64); ok {
			*p = number
			return true
		}
	case *float64:
		if number, ok := value.(float64); ok {
			*p = number
			return true
		}
	case *bool:
		if truth, ok := value.(bool); ok {
			*p = truth
			return true
		}
	case *time.Time:
		if moment, ok := value.(time.Time); ok {
			*p = moment
			return true
		}
	}
	return false
}

// setProperty sets the property that ptr points at, or is a cast of, from a
// database value. NULL is the property's zero value. The property is left alone
// when the value can't be converted to its type.
func (dbsys *SystemFields) setProperty(ptr any, value any) error {
	if holdsTime(ptr) {
		var err error
		if value, err = dbsys.timeOf(value); err != nil {
			return err
		}
	}
	switch property := ptr.(type) {
	case Cast:
		return property.FromDatabase(value)
	case *string:
		return assignOrZero(property, value)
	case *int64:
		return assignOrZero(property, value)
	case *float64:
		return assignOrZero(property, value)
	case *bool:
		return assignOrZero(property, value)
	case *time.Time:
		return assignOrZero(property, value)
	case *int:
		if value == nil {
			*property = 0
			return nil
		}
		panic("use int64 instead of int for DB fields, to avoid overflow")
	default:
		if value == nil {
			return nil
		}
		// Skipping the value would lose it: the next Update would
		// overwrite the column with the property's zero value.
		panic(fmt.Sprintf("db: a column can't be read into a %T, use string, int64, float64, bool or time.Time, or a cast such as JSON or Nullable", ptr))
	}
}

// timeField is a cast of a time.Time.
type timeField interface{ holdsTime() bool }

func holdsTime(ptr any) bool {
	if cast, ok := ptr.(timeField); ok {
		return cast.holdsTime()
	}
	_, ok := ptr.(*time.Time)
	return ok
}

// timeOf is a value read for a time. A column declared as text holds the time as
// text, and how it is written there is up to the database, so its driver reads
// it.
func (dbsys *SystemFields) timeOf(value any) (any, error) {
	if bytes, ok := value.([]byte); ok {
		value = string(bytes)
	}
	if text, ok := value.(string); ok {
		if driver := dbsys.DBConnection().Driver; driver != nil {
			return driver.ParseTime_(text)
		}
	}
	return value, nil
}

func assignOrZero[T any](property *T, value any) error {
	if value == nil {
		*property = *new(T)
		return nil
	}
	return assign(property, value)
}
