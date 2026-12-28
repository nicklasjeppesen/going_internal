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
	callerMeethod   string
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
	belong.relationToEntiy.SetRelationshipHolder(belong.callerMeethod, response)
}

func (belong *HasManyMorphRelation[T]) Items() collections.Collection[T] {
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
func (belong *HasManyMorphRelation[T]) LoadMany(parents []ISystemFields, relationkey string) {
	belong.setparent(parents[0]) // Setting Foreign key

	var localIds = make([]any, len(parents))                      // List of company id's
	var localHolder = make(map[any][]ISystemFields, len(parents)) // key = company id, value: companies

	for index, parent := range parents {
		var localId, _ = parent.Value(belong.localKey)
		localIds[index] = localId
		localHolder[localId] = append(localHolder[localId], parent)
	}

	foreignName := belong.morph + "_type"
	foreIgnId := belong.morph + "_id"

	var relationships = belong.Holder.
		Where(foreignName, parents[0].GetName()).
		WhereIn(foreIgnId, localIds).Get() // users

	var resultsSet = map[any]collections.Collection[T]{}
	for _, user := range relationships {
		var relation_id, _ = user.Value(foreIgnId) // User primary id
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

func NewHasManyMorph[T IDB[T]](holder T, relationToEntiy IRepository) *HasManyMorphRelation[T] {
	return &HasManyMorphRelation[T]{
		Holder:          holder,
		localKey:        "id",
		morph:           holder.GetName() + "able",
		relationToEntiy: relationToEntiy,
		callerMeethod:   CallerMethodName(),
	}
}
