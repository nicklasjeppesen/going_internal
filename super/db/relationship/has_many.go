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
	callerMeethod   callerMethod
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

	belong.relationToEntiy.SetRelationshipHolder(belong.callerMeethod.name(), response)
}

func (belong *HasManyRelation[T]) Items() collections.Collection[T] {
	if relation := belong.relationToEntiy.GetRelationshipHolder(belong.callerMeethod.name()); len(relation) > 0 {
		results := relation[0].(collections.Collection[T])
		return results
	}
	return nil
}

// LoadMany is Load for many parents, with one query.
func (belong *HasManyRelation[T]) LoadMany(parents []ISystemFields, relationkey string) {
	belong.setparent(parents[0]) // Setting Foreign key
	ids := localValues(parents, belong.localKey)
	if len(ids) == 0 {
		return
	}
	related := belong.Apply(belong.Holder.WhereIn(belong.foreignKey, ids)).Get()
	setMany(parents, belong.localKey, relationkey, related, belong.foreignKey)
}

func NewHasMany[T IDB[T]](holder T, relationToEntiy IRepository) *HasManyRelation[T] {
	hasMany := &HasManyRelation[T]{
		Holder:          holder,
		localKey:        "id",
		relationToEntiy: relationToEntiy,
		callerMeethod:   callerMethodOf(relationToEntiy),
	}
	hasMany.setparent(relationToEntiy)
	hasMany.newQueryModifiers(hasMany)
	return hasMany
}
