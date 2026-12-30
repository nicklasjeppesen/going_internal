package relationship

import (
	"errors"
	"fmt"

	"github.com/nicklasjeppesen/going_internal/super/collections"
	"github.com/nicklasjeppesen/going_internal/super/db/internal/model"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

type BelongsToManyRelation[T IDBConnection[T]] struct {
	pivotTable    string
	Holder        T      // The relationship DB
	localKey      string // Local key in foreign table
	foreignKey    string // ForeignKey, e.g. table user has company_id, then company_id is the foreignKey
	pivotsColumns []string
	relation      IRepository
	callerMethod  callerMethod

	QueryModifiers[T, *BelongsToManyRelation[T]]
	wherePivots   []whereCondition // filter on pivot table
	wherePivotsIn []whereCondition // filters on pivot table
	orderByPivots []orderCondition // sorting on pivot table
	pivotError    error            // why reading the pivot table failed
}

func (belong *BelongsToManyRelation[T]) WherePivot(column string, values ...any) *BelongsToManyRelation[T] {
	belong.wherePivots = append(belong.wherePivots, whereCondition{column: column, values: values})
	return belong
}

func (belong *BelongsToManyRelation[T]) WherePivotIn(column string, values []any) *BelongsToManyRelation[T] {
	belong.wherePivotsIn = append(belong.wherePivotsIn, whereCondition{column: column, values: values})
	return belong
}

// OrderByPivot orders the related rows by a column of the pivot table. It
// decides over the relation's OrderBy.
func (belong *BelongsToManyRelation[T]) OrderByPivot(column string) *BelongsToManyRelation[T] {
	belong.orderByPivots = append(belong.orderByPivots, orderCondition{column: column, desc: false})
	return belong
}

func (belong *BelongsToManyRelation[T]) OrderByPivotDesc(column string) *BelongsToManyRelation[T] {
	belong.orderByPivots = append(belong.orderByPivots, orderCondition{column: column, desc: true})
	return belong
}

func (belong *BelongsToManyRelation[T]) ForeignKey(column string) *BelongsToManyRelation[T] {
	belong.foreignKey = column
	return belong
}

func (belong *BelongsToManyRelation[T]) LocalKey(column string) *BelongsToManyRelation[T] {
	belong.localKey = column
	return belong
}

func (belong *BelongsToManyRelation[T]) Pivots(column ...string) *BelongsToManyRelation[T] {
	belong.pivotsColumns = column
	return belong
}

func (belong *BelongsToManyRelation[T]) PivotTable(table string) *BelongsToManyRelation[T] {
	belong.pivotTable = table
	return belong
}

func (belong *BelongsToManyRelation[T]) PivotCols(column ...string) *BelongsToManyRelation[T] {
	belong.pivotsColumns = column
	return belong
}

func (belong *BelongsToManyRelation[T]) GetName() string {
	return belong.Holder.GetName()
}

func (belong *BelongsToManyRelation[T]) Items() collections.Collection[T] {
	if relation := belong.relation.GetRelationshipHolder(belong.callerMethod.name()); len(relation) != 0 {
		if collec, err := relation[0].(collections.Collection[T]); err == true {
			return collec
		}
	}
	return nil
}

// Err is why the last Load or LoadMany failed, or nil.
func (belong *BelongsToManyRelation[T]) Err() error {
	return errors.Join(belong.pivotError, belong.Holder.Err())
}

func (belong *BelongsToManyRelation[T]) Load() {

	var pivotsmap = belong.getPivotMap([]any{belong.relation.PrimaryKey()})
	if len(pivotsmap) == 0 {
		belong.relation.SetRelationshipHolder(belong.callerMethod.name(), nil) // there may have been some the last time
		return
	}

	var relationsObjects = belong.getRelations(pivotsmap)[countKey(belong.relation.PrimaryKey())]
	belong.relation.SetRelationshipHolder(belong.callerMethod.name(), relationsObjects)
}

// relationHolder: define the object with belongs to many relationships
// strategy:
// 1: create a map: of the concret value: of its ids in pivot and value of its object, first.
// 2: Then Get all the pivots rows, and store them in a map, where relationship id i the key, the the row is the value.
// 3: Then Get all the relationships objects.
//   - When we loop through all the relations objects: we look up the ids' i the intermedia map, for relationshipHolder Id,
//   - and then we look up the relationShipholder id in the first map, to get the object, and store the relation there.
func (belong *BelongsToManyRelation[T]) LoadMany(relationee []ISystemFields, relationkey string) {

	var pivots = belong.getPivotValues(relationee)
	if len(pivots) == 0 {
		return
	}

	// map of relationee id as key, and relations object as value
	Relations := belong.getRelations(pivots)

	// set each relation to its relationee's relationship holder
	for _, parent := range relationee {
		if result, ok := Relations[countKey(parent.PrimaryKey())]; ok {
			parent.SetRelationshipHolder(relationkey, result)
		}
	}
}

// return a map of pivots values
func (belong *BelongsToManyRelation[T]) getPivotValues(relationHolders []ISystemFields) []map[string]any {

	// Step 1: Get a list of foreign ids
	var relationHolderIds = make([]any, len(relationHolders)) // list of foreign values

	for index, relationHolder := range relationHolders {
		var relationHolderId = relationHolder.PrimaryKey()
		relationHolderIds[index] = relationHolderId
	}

	// step 2: Get the pivots values, creating a array of foreign values, and a map.
	return belong.getPivotMap(relationHolderIds)
}

func (belong *BelongsToManyRelation[T]) getPivotMap(relationHolderIds []any) []map[string]any {

	// step 1: Get the pivots values, creating a array of foreign values, and a map.
	pivotsResults := belong.pivotsResults(relationHolderIds)

	// step 3: create a pivot map and return it
	return belong.createPivotMap(pivotsResults)

}

// execute SQL to get pivots values from pivot table
func (belong *BelongsToManyRelation[T]) pivotsResults(ids []any) [][]any {

	pivotDriver := belong.Holder.GetDriver().Clone()
	pivotDriver.SetTable(belong.pivotTable)

	pivotDriver.WhereIn_(belong.localKey, ids)

	for _, w := range belong.wherePivots {
		pivotDriver.Where_(w.column, w.values)
	}

	for _, w := range belong.wherePivotsIn {
		pivotDriver.WhereIn_(w.column, w.values)
	}

	for _, o := range belong.orderByPivots {
		if o.desc {
			pivotDriver.OrderByDesc_(o.column)
		} else {
			pivotDriver.OrderBy_(o.column)
		}
	}
	rows := pivotDriver.Get_(belong.Holder.DbConn(), belong.pivotColumns())
	belong.pivotError = pivotDriver.ReadError_()
	return rows
}

// Get columns for the pivot tables: the two keys and the Pivots columns. A
// pivot table needs no id column of its own.
func (belong *BelongsToManyRelation[T]) pivotColumns() []string {
	var systemColumns = []string{belong.localKey, belong.foreignKey}
	var accKeys = append(systemColumns, belong.pivotsColumns...)
	return accKeys
}

// Create a pivot map from the result of the pivot
func (belong *BelongsToManyRelation[T]) createPivotMap(results [][]any) []map[string]any {

	pivotMap := make([]map[string]any, len(results))
	for index, pivot := range results {
		_pivotMap := make(map[string]any)
		for i, column := range belong.pivotColumns() {
			_pivotMap[column] = *pivot[i].(*any)
		}
		pivotMap[index] = _pivotMap
	}
	return pivotMap

}

// getRelations are the related rows of each parent, by the countKey of the
// parent's id.
func (belong *BelongsToManyRelation[T]) getRelations(pivots []map[string]any) map[string]collections.Collection[T] {
	relatedIds := make([]any, 0, len(pivots))
	pivotsOf := make(map[string][]map[string]any, len(pivots)) // by the related row's id
	for _, pivot := range pivots {
		related := pivot[belong.foreignKey]
		if related == nil {
			continue
		}
		key := countKey(related)
		if pivotsOf[key] == nil {
			relatedIds = append(relatedIds, related)
		}
		pivotsOf[key] = append(pivotsOf[key], pivot)
	}

	query := belong.Holder.WhereIn(belong.Holder.PrimaryKeyName(), relatedIds)
	query = belong.QueryModifiers.Apply(query)
	rows := query.Get()

	out := map[string]collections.Collection[T]{}
	isUsed := map[string]bool{}
	add := func(row T, pivot map[string]any) {
		if len(belong.pivotsColumns) > 0 {
			// The pivot values belong to this parent, so a row that several
			// parents have can't be the same model.
			if key := countKey(row.PrimaryKey()); isUsed[key] {
				row = model.CopyRow(row).(T)
			} else {
				isUsed[key] = true
			}
			for _, column := range belong.pivotsColumns {
				row.SetPivotsValue(column, pivot[column])
			}
		}
		parent := countKey(pivot[belong.localKey])
		out[parent] = out[parent].Add(row)
	}

	if len(belong.orderByPivots) == 0 {
		for _, row := range rows {
			for _, pivot := range pivotsOf[countKey(row.PrimaryKey())] {
				add(row, pivot)
			}
		}
		return out
	}

	// The pivot rows are in the order that was asked for.
	position := make(map[string]int, len(rows))
	for index, row := range rows {
		position[countKey(row.PrimaryKey())] = index
	}
	for _, pivot := range pivots {
		if index, ok := position[countKey(pivot[belong.foreignKey])]; ok {
			add(rows[index], pivot)
		}
	}
	return out
}

// PivotData is values for the pivot table's own columns.
type PivotData map[string]any

// Attach relates the parent to one or more rows, by their ids. Give a map to
// write the pivot table's own columns too:
//
//	todo.Assignees().Attach(3, 7)
//	todo.Assignees().Attach(map[any]PivotData{3: {"role": "owner"}, 7: {"role": "viewer"}})
//
// The error is about every one that wasn't attached; the others are.
func (belong *BelongsToManyRelation[T]) Attach(args ...any) error {
	var attachErrors []error
	attach := func(id any, pivot map[string]any) {
		if err := belong.attach(map[any]map[string]any{id: pivot}); err != nil {
			attachErrors = append(attachErrors, err)
		}
	}
	for _, arg := range args {
		switch value := arg.(type) {
		case string, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
			attach(value, nil)
		case map[any]PivotData:
			for id, pivot := range value {
				attach(id, pivot)
			}
		case map[any]map[string]any:
			for id, pivot := range value {
				attach(id, pivot)
			}
		default:
			attachErrors = append(attachErrors, fmt.Errorf("db: Attach takes ids or a map[any]PivotData, not a %T", arg))
		}
	}
	return errors.Join(attachErrors...)
}

// Saving relationships.
//
// Attach a relation to many
func (belong *BelongsToManyRelation[T]) attach(input map[any]map[string]any) error {
	pivotDriver := belong.Holder.GetDriver().Clone()
	pivotDriver.SetTable(belong.pivotTable)

	for foreignId, pivotMap := range input {
		var systemColumns = []string{belong.localKey, belong.foreignKey}
		id := belong.relation.PrimaryKey()
		var values = []any{id, foreignId}

		belong.Holder.Systemcolumns()

		for pivotKey, pivotValue := range pivotMap {
			systemColumns = append(systemColumns, pivotKey)
			values = append(values, pivotValue)
		}
		if _, err := pivotDriver.Save_(belong.Holder.DbConn(), systemColumns, values, nil); err != nil {
			return err
		}
	}
	return nil
}

// Detach removes the pivot rows between the parent and the related ids;
// without ids it removes all of the parent's pivot rows:
//
//	todo.Assignees().Detach(3, 7) // DELETE … WHERE todo_id = ? AND user_id IN (3, 7)
//	todo.Assignees().Detach()     // DELETE … WHERE todo_id = ?
func (belong *BelongsToManyRelation[T]) Detach(ids ...any) error {
	pivotDriver := belong.Holder.GetDriver().Clone()
	pivotDriver.SetTable(belong.pivotTable)

	pivotDriver.Where_(belong.localKey, []any{belong.relation.PrimaryKey()})
	if len(ids) > 0 {
		pivotDriver.WhereIn_(belong.foreignKey, ids)
	}
	return pivotDriver.Delete_(belong.Holder.DbConn(), nil)
}

// Updating exisiting pivot values. When there is no such pivot row,
// errors.Is(err, sql.ErrNoRows) is true.
//   - ex.
//   - user.DB().Where("id", 1).First().Chat().UpdateExistingPivot(map[any]map[string]any{
//     1: map[string]any{"tt": "New value"}}) //Attach(1)

// ex. 2 :
// user.DB().Where("id", 1).First().Chat().UpdateExistingPivot(func() map[any]map[string]any {
// user.DB().First() // Do more stuff
// return map[any]map[string]any{"T": nil}
// }())
func (belong *BelongsToManyRelation[T]) UpdateExistingPivot(input map[any]map[string]any) error {

	for foreignId, pivotMap := range input {
		pivotDriver := belong.Holder.GetDriver().Clone()
		pivotDriver.SetTable(belong.pivotTable)

		pivotDriver.
			Where_(belong.localKey, []any{belong.relation.PrimaryKey()}).
			Where_(belong.foreignKey, []any{foreignId})

		var systemColumns = []string{}
		var values = []any{}

		for pivotKey, pivotValue := range pivotMap {
			systemColumns = append(systemColumns, pivotKey)
			values = append(values, pivotValue)
		}

		if err := pivotDriver.Update_(belong.Holder.DbConn(), systemColumns, values); err != nil {
			return err
		}
	}
	return nil
}

func NewBelongsToMany[T IDBConnection[T]](current T, relationToEntiy IRepository) *BelongsToManyRelation[T] {

	var relation = BelongsToManyRelation[T]{
		Holder:       current,
		relation:     relationToEntiy,
		callerMethod: callerMethodOf(relationToEntiy),
	}

	// Create basis object
	parentTable := removeTrailingS(relationToEntiy.GetTable())
	childParentTable := removeTrailingS(current.GetTable())
	relation.pivotTable = PivotTableName(childParentTable, parentTable)
	relation.localKey = parentTable + "_id"
	relation.foreignKey = childParentTable + "_id"
	relation.newQueryModifiers(&relation)

	return &relation
}
