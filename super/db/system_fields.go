package db

import (
	"errors"
	"fmt"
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
	dbCreator types.DBCreator          `json:"-"`
	self      func() types.IRepository `json:"-"`

	// loadedColumns are the columns that were NULL or unreadable when the row
	// was loaded (see loaded_columns.go). Copies of the model share the map, so
	// it is replaced and never changed.
	loadedColumns map[string]loadedColumn
}

func (dbsys *SystemFields) RelationsToJson() map[string]any {
	return util.MapToJson(dbsys.RelationshipsHolder)
}

func (dbsys *SystemFields) SetRelationshipHolder(key string, value any) {
	if dbsys.RelationshipsHolder == nil {
		dbsys.RelationshipsHolder = map[string][]any{}
	}
	currentVal := dbsys.RelationshipsHolder[key]
	currentVal = append(currentVal, value)
	dbsys.RelationshipsHolder[key] = currentVal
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
	return dbsys.self()
}

func (dbsys *SystemFields) PrimaryKey() any {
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
		return f(dbsys.mapping(key)), nil
	}
	if val, ok := dbsys.systemHolder(key); ok {
		return val, nil
	}
	return types.ValueHolder{}, errors.New("key does not exists")
}

// look for a a given value first for system, then for Custom defined value
func (dbsys *SystemFields) Value(key string) (any, error) {
	if cast, ok := dbsys.mapping(key).(Cast); ok {
		return cast.ToDatabase()
	}
	if val, err := dbsys.checkValue(key); err == nil {
		return val.Getter(), nil
	} else {
		return nil, err
	}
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

// Check if a given value
func (dbsys *SystemFields) SetValue(key string, value any) error {
	if cast, ok := dbsys.mapping(key).(Cast); ok {
		return cast.FromDatabase(value)
	}
	if val, err := dbsys.checkValue(key); err == nil {
		val.Setter(value)
		return nil
	} else {
		return err
	}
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
	var keys = []string{}
	for key := range dbsys.DBSetUp().ValueHolder {
		keys = append(keys, key)
	}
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
		}, Setter: func(val any) { dbsys.Id = val.(int64) }}, true
	case "created_at":
		return types.ValueHolder{Getter: func() any { return dbsys.Created_at }, Setter: func(val any) { dbsys.Created_at = val.(time.Time) }}, true
	case "updated_at":
		return types.ValueHolder{Getter: func() any { return dbsys.Updated_at }, Setter: func(val any) { dbsys.Updated_at = val.(time.Time) }}, true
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
	return dbsys.dbCreator
}

// Return the default DB connnection based on the env file
// Maybe this should be removed to factory in Driver
func (dbsys *SystemFields) SetDBConnection(creator types.DBCreator) {
	dbsys.dbCreator = creator
}

// Add Value from a DB select to the model. The error names the columns a cast
// couldn't read; the rest of the row is loaded.
func (dbsys *SystemFields) AddDBVal(keys []string, syskeys []string, values []any) error {
	if len(values) == 0 {
		return nil
	}
	// Build the mappers once per row, not once per column.
	columns := dbsys.DBSetUp().ValueHolder
	loadedColumns := map[string]loadedColumn{}
	var readErrors []error
	for index, key := range keys {
		var value = *(values[index].(*any))
		if _, ok := dbsys.Columns[key].(indexField); ok {
			continue // only written, see BlindIndex
		}
		if cast, ok := dbsys.mapping(key).(Cast); ok {
			err := cast.FromDatabase(value)
			if err != nil {
				readErrors = append(readErrors, fmt.Errorf("read %s.%s: %w", dbsys.Table, key, err))
			}
			if err != nil || value == nil {
				loadedColumns[key] = dbsys.loadedAs(key, err)
			}
			continue
		}
		if value == nil {
			loadedColumns[key] = dbsys.loadedAs(key, nil)
			continue
		}
		columns[key].Setter(value)
	}
	dbsys.loadedColumns = loadedColumns
	system := dbsys.SystemMapper().ValueHolder
	for index, key := range syskeys {
		system[key].Setter(*(values[len(keys)+index].(*any)))
	}
	return errors.Join(readErrors...)
}

// Creating the DBMapper for setting and getting columns value
func (dbsys *SystemFields) DBSetUp() types.DBMapper {
	var DBMapper = map[string]types.ValueHolder{}
	for columnName := range dbsys.Columns {
		DBMapper[columnName] = f(dbsys.mapping(columnName))
	}
	return types.DBMapper{ValueHolder: DBMapper}
}

// Responsible for creating a Valueholder,
// Valueholder gives a getter and a setter to a struct value
func f(ptr any) types.ValueHolder {
	return types.ValueHolder{
		Getter: func() any {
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
		},
		Setter: func(val any) {
			switch p := ptr.(type) {
			case Cast:
				if err := p.FromDatabase(val); err != nil {
					panic(fmt.Sprintf("db: %v", err))
				}
			case *string:
				*p = val.(string)
			case *int64:
				*p = val.(int64)
			case *int:
				panic("use int64 instead of int for DB fields, to avoid overflow")
			case *float64:
				*p = val.(float64)
			case *bool:
				converted, err := toBool(val)
				if err != nil {
					panic(fmt.Sprintf("db: %v", err))
				}
				*p = converted
			case *time.Time:
				converted, err := toTime(val)
				if err != nil {
					panic(fmt.Sprintf("db: %v", err))
				}
				*p = converted
			default:
				// Skipping the value would lose it: the next Update would
				// overwrite the column with the property's zero value.
				panic(fmt.Sprintf("db: a column can't be read into a %T, use string, int64, float64, bool or time.Time, or a cast such as JSON or Nullable", ptr))
			}
		},
	}
}
