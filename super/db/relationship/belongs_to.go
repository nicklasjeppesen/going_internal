package relationship

import (
	"errors"
	"fmt"

	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

type BelongsTo[T IDBConnection[T]] struct {
	Holder          T // The relationship DB
	pivotTable      string
	localKey        string // Local key in foreign table
	foreignKey      string // ForeignKey, e.g. table user has company_id, then company_id is the foreignKey
	pivotsColumns   []string
	primaryId       any
	relation        ISystemFields
	relationToEntiy IRepository
	callerMeethod   string
	loadError       error // why the last Load or LoadMany failed
}

func (belong *BelongsTo[T]) Attach(relation IRepository) error {
	return belong.relation.SetValue(belong.foreignKey, relation.PrimaryKey())
}

func (belong *BelongsTo[T]) Save(relation IRepository) error {
	panic("Method not implemented")
}

// Set the local key, determined by its name + "_id"
// Ex. user table might hav the column company_id, which is the foreign key
// Sets the local key for the relationship
func (belong *BelongsTo[T]) ForeignKey(column string) *BelongsTo[T] {
	belong.foreignKey = column
	return belong
}

// Asume a table follow the convension of id as primary key, if other key is used, then set it here
func (belong *BelongsTo[T]) LocalKey(column string) *BelongsTo[T] {
	belong.localKey = column
	return belong
}

// Set the The foreign key based on the table name
func (belong *BelongsTo[T]) setparent(relation ISystemFields) {
	if belong.foreignKey != "" {
		return
	}
	belong.foreignKey = removeTrailingS(belong.Holder.GetTable()) + "_id"
	belong.relation = relation
}

func (belong *BelongsTo[T]) Item() T {
	if relation := belong.relationToEntiy.GetRelationshipHolder(belong.callerMeethod); len(relation) > 0 {
		return relation[0].(T)
	}
	return belong.Holder

}

// Err is why the last Load or LoadMany failed, or nil.
func (belong *BelongsTo[T]) Err() error {
	return belong.loadError
}

func (belong *BelongsTo[T]) Load() {
	parent := belong.relationToEntiy
	belong.setparent(parent) // Setting Foreign key
	// Run SELECT query
	var keys = belong.Holder.GetKeys()
	var syskeys = belong.Holder.Systemcolumns()
	var accKeys = append(keys, syskeys...)
	var defaultConn = belong.Holder.DBConnection()

	dbconn := belong.Holder.DBConnection().Driver.Open(defaultConn.ConnectionString) // shared pool

	var foreignKeyValue, _ = parent.Value(belong.foreignKey)
	var driver = belong.Holder.DBConnection().Driver
	driver.SetTable(belong.Holder.GetTable())
	var values = driver.Where_(belong.localKey, []any{foreignKeyValue}).First_(dbconn, accKeys)
	belong.loadError = driver.ReadError_()
	belong.loadError = errors.Join(belong.loadError, belong.Holder.AddDBVal(keys, syskeys, values))

	parent.SetRelationshipHolder(belong.callerMeethod, belong.Holder)

	// Eager-load nested relations requested on the holder (e.g. .WithUser())
	if values != nil {
		for _, relation := range belong.Holder.GetWith() {
			belong.loadError = errors.Join(belong.loadError, LoadSingle(belong.Holder, relation))
		}
	}
}

// Strategy: build a list and a map of the local ids,
// where the ids and the values themselves live in a map.
// Once the values have been fetched with Get, they are looped over and attached to the local values that way.
// Running time: O(N * 2)
func (belong *BelongsTo[T]) LoadMany(parents []ISystemFields, relationkey string) {

	belong.setparent(parents[0]) // Setting Foreign key

	var localIds = make([]any, len(parents)) // list of foreign values
	var localHolder = make(map[any][]ISystemFields, len(parents))
	for index, parent := range parents {

		var localId, _ = parent.Value(belong.foreignKey)
		localIds[index] = localId

		localIdString := fmt.Sprintf("%v", localId)
		localHolder[localIdString] = append(localHolder[localIdString], parent)
	}

	var keys = belong.Holder.GetKeys()
	var syskeys = belong.Holder.Systemcolumns()
	var accKeys = append(keys, syskeys...)
	var defaultConn = belong.Holder.DBConnection()

	dbconn := belong.Holder.DBConnection().Driver.Open(defaultConn.ConnectionString) // shared pool

	var driver = belong.Holder.DBConnection().Driver
	driver.SetTable(belong.Holder.GetTable())

	var values = driver.WhereIn_(belong.localKey, localIds).Get_(dbconn, accKeys)
	belong.loadError = driver.ReadError_()

	var relationships = make([]ISystemFields, len(values))
	for i := range relationships {

		temp := belong.Holder.CopySelf()
		belong.loadError = errors.Join(belong.loadError, temp.AddDBVal(keys, syskeys, values[i]))

		// Eager-load nested relations requested on the holder (e.g. .WithUser())
		for _, relation := range belong.Holder.GetWith() {
			belong.loadError = errors.Join(belong.loadError, LoadSingle(temp, relation))
		}

		relationships[i] = temp
	}

	for _, company := range relationships {
		var relation_id, _ = company.Value(belong.localKey)
		if relation_id == nil {
			continue
		}
		var relationIdString = fmt.Sprintf("%v", relation_id)
		var _relation, ok = localHolder[relationIdString]
		if ok {
			for _, value := range _relation {
				value.SetRelationshipHolder(relationkey, company)
			}
		}
	}
}

func NewBelongsTo[T IDBConnection[T]](currentEntity T, RelationToEntiy IRepository) *BelongsTo[T] {
	return &BelongsTo[T]{
		Holder:          currentEntity,
		localKey:        "id",
		relationToEntiy: RelationToEntiy,
		callerMeethod:   CallerMethodName(),
	}

}
