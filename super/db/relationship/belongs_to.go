package relationship

import (
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

type BelongsTo[T IDBConnection[T]] struct {
	Holder          T      // The relationship DB
	localKey        string // Local key in foreign table
	foreignKey      string // ForeignKey, e.g. table user has company_id, then company_id is the foreignKey
	relationToEntiy IRepository
	callerMeethod   callerMethod
	loadError       error // why the last Load or LoadMany failed
}

// Attach makes the model belong to relation: its foreign key gets relation's
// local key (normally its id). It isn't written before the model is saved:
//
//	if err := user.Company().Attach(company); err != nil {
//		return err
//	}
//	return user.Update()
func (belong *BelongsTo[T]) Attach(relation IRepository) error {
	belong.setForeignKey()
	key, err := parentKey(relation, belong.localKey)
	if err != nil {
		return err
	}
	if err := belong.relationToEntiy.SetValue(belong.foreignKey, key); err != nil {
		return err
	}
	if item, ok := relation.(T); ok {
		belong.relationToEntiy.SetRelationshipHolder(belong.callerMeethod.name(), item)
	} else {
		belong.relationToEntiy.SetRelationshipHolder(belong.callerMeethod.name(), nil)
	}
	return nil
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

// setForeignKey sets the foreign key based on the table name, unless ForeignKey
// chose one.
func (belong *BelongsTo[T]) setForeignKey() {
	if belong.foreignKey == "" {
		belong.foreignKey = removeTrailingS(belong.Holder.GetTable()) + "_id"
	}
}

func (belong *BelongsTo[T]) Item() T {
	if relation := belong.relationToEntiy.GetRelationshipHolder(belong.callerMeethod.name()); len(relation) > 0 {
		return relation[0].(T)
	}
	return belong.Holder

}

// Err is why the last Load or LoadMany failed, or nil.
func (belong *BelongsTo[T]) Err() error {
	return belong.loadError
}

// Load finds the model's owner with the owner's own query, so it is in the
// transaction the model was made in, and loads the relations asked for with With
// on the owner too.
func (belong *BelongsTo[T]) Load() {
	belong.setForeignKey()
	belong.loadError = nil
	parent := belong.relationToEntiy
	if foreignKeyValue, _ := parent.Value(belong.foreignKey); foreignKeyValue != nil {
		belong.Holder.Where(belong.localKey, foreignKeyValue).First()
		belong.loadError = belong.Holder.Err()
	}
	parent.SetRelationshipHolder(belong.callerMeethod.name(), belong.Holder)
}

// LoadMany is Load for many models, with one query for all their owners.
func (belong *BelongsTo[T]) LoadMany(parents []ISystemFields, relationkey string) {
	belong.setForeignKey()
	belong.loadError = nil

	children := byValue(parents, belong.foreignKey)
	if len(children) == 0 {
		return
	}
	owners := belong.Holder.WhereIn(belong.localKey, localValues(parents, belong.foreignKey)).Get()
	belong.loadError = belong.Holder.Err()

	for _, owner := range owners {
		key, _ := owner.Value(belong.localKey)
		for _, child := range children[countKey(key)] {
			child.SetRelationshipHolder(relationkey, owner)
		}
	}
}

func NewBelongsTo[T IDBConnection[T]](currentEntity T, RelationToEntiy IRepository) *BelongsTo[T] {
	return &BelongsTo[T]{
		Holder:          currentEntity,
		localKey:        "id",
		relationToEntiy: RelationToEntiy,
		callerMeethod:   callerMethodOf(RelationToEntiy),
	}
}
