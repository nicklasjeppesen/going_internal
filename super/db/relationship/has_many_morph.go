package relationship

import (
	"github.com/nicklasjeppesen/going_internal/super/collections"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

type HasManyMorphRelation[T IDB[T]] struct {
	Holder          T
	localKey        string // Local key in foreign table
	foreignKey      string // foreign key, e.g. table user has company_id, then company_id is the foreignKey
	relation        ISystemFields
	morph           string
	relationToEntiy IRepository
	callerMeethod   callerMethod
}

// ex. company have comments,
func (belong *HasManyMorphRelation[T]) Attach(data T) error {

	data = data.DB(belong.Holder.GetCtx())

	return belong.Save(data)
}

// Save saves data as one of the parent's morph children: <morph>_id gets the
// parent's local key (normally its id) and <morph>_type the parent's name,
// the same columns Load reads.
func (belong *HasManyMorphRelation[T]) Save(data IRepository) error {
	key, err := parentKey(belong.relationToEntiy, belong.localKey)
	if err != nil {
		return err
	}
	if err := data.SetValue(belong.morph+"_id", key); err != nil {
		return err
	}
	if err := data.SetValue(belong.morph+"_type", belong.relationToEntiy.GetName()); err != nil {
		return err
	}
	_, err = data.SaveNonGenerics()
	return err
}

// Set the local key, determined by its name + "_id"
// Ex. user table might hav the column company_id, which is the foreign key
// Sets the local key for the relationship
func (belong *HasManyMorphRelation[T]) ForeignKey(column string) *HasManyMorphRelation[T] {
	belong.foreignKey = column
	return belong
}

// Asume a table follow the convension of id as primary key, if other key is used, then set it here

func (belong *HasManyMorphRelation[T]) LocalKey(column string) *HasManyMorphRelation[T] {
	belong.localKey = column
	return belong
}

func (belong *HasManyMorphRelation[T]) setparent(relation ISystemFields) {
	if belong.foreignKey != "" {
		return
	}
	belong.foreignKey = removeTrailingS(relation.GetTable()) + "_id"
	belong.relation = relation
}

// Err is why the last Load or LoadMany failed, or nil.
func (belong *HasManyMorphRelation[T]) Err() error {
	return belong.Holder.Err()
}

func (belong *HasManyMorphRelation[T]) Load() {
	belong.setparent(belong.relationToEntiy) // Setting Foreign key
	foreignName := belong.morph + "_type"
	foreIgnId := belong.morph + "_id"

	var localKeyValue, _ = belong.relationToEntiy.Value(belong.localKey)
	if localKeyValue == nil {
		return
	}
	response := belong.Holder.Where(foreignName, belong.relationToEntiy.GetName()).
		Where(foreIgnId, localKeyValue).Get()
	belong.relationToEntiy.SetRelationshipHolder(belong.callerMeethod.name(), response)
}

func (belong *HasManyMorphRelation[T]) Items() collections.Collection[T] {
	if relation := belong.relationToEntiy.GetRelationshipHolder(belong.callerMeethod.name()); len(relation) > 0 {
		results := relation[0].(collections.Collection[T])
		return results
	}
	return nil
}

// LoadMany is Load for many parents, with one query.
func (belong *HasManyMorphRelation[T]) LoadMany(parents []ISystemFields, relationkey string) {
	belong.setparent(parents[0]) // Setting Foreign key
	ids := localValues(parents, belong.localKey)
	if len(ids) == 0 {
		return
	}
	foreignKey := belong.morph + "_id"
	related := belong.Holder.
		Where(belong.morph+"_type", parents[0].GetName()).
		WhereIn(foreignKey, ids).Get()
	setMany(parents, belong.localKey, relationkey, related, foreignKey)
}

func NewHasManyMorph[T IDB[T]](holder T, relationToEntiy IRepository) *HasManyMorphRelation[T] {
	return &HasManyMorphRelation[T]{
		Holder:          holder,
		localKey:        "id",
		morph:           holder.GetName() + "able",
		relationToEntiy: relationToEntiy,
		callerMeethod:   callerMethodOf(relationToEntiy),
	}
}
