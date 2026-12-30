package relationship

import (
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

type HasOneRelation[T IDB[T]] struct {
	Holder          T
	localKey        string // Local key in foreign table
	foreignKey      string // foreign key, e.g. table user has company_id, then company_id is the foreignKey
	relation        ISystemFields
	relationToEntiy IRepository
	callerMeethod   callerMethod
	QueryModifiers[T, *HasOneRelation[T]]
}

// Save saves data as the parent's child: its foreign key gets the parent's
// local key (normally its id).
func (belong *HasOneRelation[T]) Save(data IRepository) error {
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

func (belong *HasOneRelation[T]) GetHolder() ISystemFields {
	return belong.Holder
}

// Set the local key, determined by its name + "_id"
// Ex. user table might hav the column company_id, which is the foreign key
// Sets the local key for the relationship
func (belong *HasOneRelation[T]) ForeignKey(column string) *HasOneRelation[T] {
	belong.foreignKey = column
	return belong
}

// Asume a table follow the convension of id as primary key, if other key is used, then set it here
func (belong *HasOneRelation[T]) LocalKey(column string) *HasOneRelation[T] {
	belong.localKey = column
	return belong
}

func (belong *HasOneRelation[T]) setparent(relation ISystemFields) {
	if belong.foreignKey != "" {
		return
	}
	belong.foreignKey = removeTrailingS(relation.GetTable()) + "_id"
	belong.relation = relation
}

func (belong *HasOneRelation[T]) GetName() string {
	return belong.Holder.GetName()
}

func (belong *HasOneRelation[T]) Item() T {
	if relation := belong.relationToEntiy.GetRelationshipHolder(belong.callerMeethod.name()); relation != nil {
		if len(relation) == 0 {
			return belong.Holder
		}
		return relation[0].(T)
	}
	return belong.Holder
}

// Err is why the last Load or LoadMany failed, or nil.
func (belong *HasOneRelation[T]) Err() error {
	return belong.Holder.Err()
}

func (belong *HasOneRelation[T]) Load() {

	belong.setparent(belong.relationToEntiy) // Setting Foreign key
	var localKeyValue, _ = belong.relationToEntiy.Value(belong.localKey)
	if localKeyValue == nil {
		return
	}
	//first := belong.Holder.Where(belong.foreignKey, localKeyValue).First()
	query := belong.Holder.Where(belong.foreignKey, localKeyValue)
	query = belong.Apply(query)
	first := query.First()

	belong.relationToEntiy.SetRelationshipHolder(belong.callerMeethod.name(), first)

}

// LoadMany is Load for many parents, with one query. A parent with several rows
// gets the first one, in the relation's order.
func (belong *HasOneRelation[T]) LoadMany(parents []ISystemFields, relationkey string) {
	belong.setparent(parents[0])
	ids := localValues(parents, belong.localKey)
	if len(ids) == 0 {
		return
	}
	rows := byValue(belong.Apply(belong.Holder.WhereIn(belong.foreignKey, ids)).Get(), belong.foreignKey)
	for _, parent := range parents {
		value, _ := parent.Value(belong.localKey)
		if found := rows[countKey(value)]; value != nil && len(found) > 0 {
			parent.SetRelationshipHolder(relationkey, found[0])
		}
	}
}

func NewHasOne[T IDB[T]](holder T, relationToEntiy IRepository) *HasOneRelation[T] {
	hasOne := &HasOneRelation[T]{
		Holder:          holder,
		localKey:        "id",
		relationToEntiy: relationToEntiy,
		callerMeethod:   callerMethodOf(relationToEntiy),
	}
	hasOne.newQueryModifiers(hasOne)
	return hasOne
}
