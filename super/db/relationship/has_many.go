package relationship

import (
	"github.com/nicklasjeppesen/going_internal/super/collections"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

type HasManyRelation[T IDB[T]] struct {
	Holder          T
	localKey        string
	foreignKey      string
	relation        ISystemFields
	relationToEntiy IRepository
	callerMeethod   string
	QueryModifiers[T, *HasManyRelation[T]]
}

// Attach saves data as a child of the parent: its foreign key gets the
// parent's local key (normally its id).
func (belong *HasManyRelation[T]) Attach(data IRepository) error {
	return belong.Save(data)
}

// Save saves data as a child of the parent: its foreign key gets the
// parent's local key (normally its id).
func (belong *HasManyRelation[T]) Save(data IRepository) error {
	belong.setparent(belong.relationToEntiy)
	key, err := parentKey(belong.relationToEntiy, belong.localKey)
	if err != nil {
		return err
	}
	if err := data.SetValue(belong.foreignKey, key); err != nil {
		return err
	}
	_, err = data.SaveNonGenerics()
	return err
}

// Set the local key, determined by its name + "_id"
// Ex. user table might hav the column company_id, which is the foreign key
// Sets the local key for the relationship
func (belong *HasManyRelation[T]) ForeignKey(column string) *HasManyRelation[T] {
	belong.foreignKey = column
	return belong
}

// Asume a table follow the convension of id as primary key, if other key is used, then set it here

func (belong *HasManyRelation[T]) LocalKey(column string) *HasManyRelation[T] {
	belong.localKey = column
	return belong
}

func (belong *HasManyRelation[T]) setparent(relation ISystemFields) {

	if belong.foreignKey != "" {
		return
	}
	belong.foreignKey = removeTrailingS(relation.GetTable()) + "_id"
	belong.relation = relation
}

// Err is why the last Load or LoadMany failed, or nil.
func (belong *HasManyRelation[T]) Err() error {
	return belong.Holder.Err()
}

func (belong *HasManyRelation[T]) Load() {
	belong.setparent(belong.relationToEntiy) // Setting Foreign key

	var localKeyValue, _ = belong.relationToEntiy.Value(belong.localKey)
	if localKeyValue == nil {
		return
	}

	query := belong.Holder.Where(belong.foreignKey, localKeyValue)
	query = belong.Apply(query)
	response := query.Get()

	belong.relationToEntiy.SetRelationshipHolder(belong.callerMeethod, response)
}

func (belong *HasManyRelation[T]) Items() collections.Collection[T] {
	if relation := belong.relationToEntiy.GetRelationshipHolder(belong.callerMeethod); len(relation) > 0 {
		results := relation[0].(collections.Collection[T])
		return results
	}
	return nil
}

// Strategy: build a list and a map of the local ids,
// where the ids and the values themselves live in a map.
// Once the values have been fetched with Get, they are looped over and attached to the local values that way.
// Running time: O(N * 2)
func (belong *HasManyRelation[T]) LoadMany(parents []ISystemFields, relationkey string) {
	belong.setparent(parents[0]) // Setting Foreign key

	var localIds = make([]any, len(parents))                      // List of company id's
	var localHolder = make(map[any][]ISystemFields, len(parents)) // key = company id, value: companies

	for index, parent := range parents {
		var localId, _ = parent.Value(belong.localKey)
		localIds[index] = localId
		localHolder[localId] = append(localHolder[localId], parent)
	}

	var resultsSet = map[any]collections.Collection[T]{}
	query := belong.Holder.WhereIn(belong.foreignKey, localIds)
	query = belong.Apply(query)
	var relationships = query.Get()

	for _, user := range relationships {
		var relation_id, _ = user.Value(belong.foreignKey) // User primary id
		if relation_id == nil {
			continue
		}

		if _relations, ok := localHolder[relation_id]; ok {
			for _, _relation := range _relations {
				tmp := resultsSet[_relation.PrimaryKey()]
				tmp = tmp.Add(user)
				resultsSet[_relation.PrimaryKey()] = tmp

			}
		}
	}
	for _, parent := range parents {
		if result, ok := resultsSet[parent.PrimaryKey()]; ok {
			parent.SetRelationshipHolder(relationkey, result)
		}
	}
}

func NewHasMany[T IDB[T]](holder T, relationToEntiy IRepository) *HasManyRelation[T] {
	hasMany := &HasManyRelation[T]{
		Holder:          holder,
		localKey:        "id",
		relationToEntiy: relationToEntiy,
		callerMeethod:   CallerMethodName(),
	}
	hasMany.setparent(relationToEntiy)
	hasMany.newQueryModifiers(hasMany)
	return hasMany
}
