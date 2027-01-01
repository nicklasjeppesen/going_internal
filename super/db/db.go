package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	. "github.com/nicklasjeppesen/going_internal/super/collections"
	drivers "github.com/nicklasjeppesen/going_internal/super/db/drivers"
	"github.com/nicklasjeppesen/going_internal/super/db/internal/model"
	relations "github.com/nicklasjeppesen/going_internal/super/db/relationship"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
	"github.com/nicklasjeppesen/going_internal/super/events"
	global "github.com/nicklasjeppesen/going_internal/super/global"
	"github.com/nicklasjeppesen/going_internal/super/route"
	struct_to_map "github.com/nicklasjeppesen/going_internal/super/util"
)

type ActiveRecord[T IDB[T]] struct {
	*ParentDB[T]
	SystemFields

	// recordedEvents are the domain events recorded with Record and not yet
	// released (see events.go). Unexported, so never a column or in ToJson.
	recordedEvents []events.Event
}

func (activerecord *ActiveRecord[T]) BelongsTo[U IDBConnection[U]](relationFrom U) *relations.BelongsTo[U] {
	return relations.NewBelongsTo(relationFrom, activerecord)
}

func (activerecord *ActiveRecord[T]) BelongsToMany[U IDBConnection[U]](relationFrom U) *relations.BelongsToManyRelation[U] {
	return relations.NewBelongsToMany(relationFrom, activerecord)
}

func (activerecord *ActiveRecord[T]) HasOne[U IDBConnection[U]](relationFrom U) *relations.HasOneRelation[U] {
	return relations.NewHasOne(relationFrom, activerecord)
}

func (activerecord *ActiveRecord[T]) HasMany[U IDBConnection[U]](relationFrom U) *relations.HasManyRelation[U] {
	return relations.NewHasMany(relationFrom, activerecord)
}

func (activerecord *ActiveRecord[T]) HasManyMorph[U IDBConnection[U]](relationFrom U) *relations.HasManyMorphRelation[U] {
	return relations.NewHasManyMorph(relationFrom, activerecord)
}

func (activerecord *ActiveRecord[T]) BelongsToMorph[U IRepository](relatedModels []U, delegateAble string) *relations.BelongsToMorphRelation[U] {
	return relations.NewBelongsToMorph(delegateAble, relatedModels, activerecord)
}

// The relations use these through the model package.
func init() {
	model.CopyRow = func(row any) any {
		if record, ok := row.(interface{ copyRow() any }); ok {
			return record.copyRow()
		}
		return row
	}
	model.Type = func(parent any) reflect.Type {
		if record, ok := parent.(interface{ modelType() reflect.Type }); ok {
			return record.modelType()
		}
		return nil
	}
}

func (activerecord *ActiveRecord[T]) modelType() reflect.Type {
	return reflect.TypeFor[T]()
}

func (activerecord *ActiveRecord[T]) record() *ActiveRecord[T] { return activerecord }

// copyRow is another model of the same row, with the same values. BelongsToMany
// uses it when several parents have the same related row: each needs its own
// Pivots.
func (activerecord *ActiveRecord[T]) copyRow() any {
	original := *activerecord.dbChild
	copied := activerecord.newRow()
	holder, ok := any(copied).(interface{ record() *ActiveRecord[T] })
	if !ok {
		return original
	}
	// The properties are copied, but not what ActiveRecord keeps: its columns
	// point at the properties of the model they were made for.
	record := *holder.record()
	reflect.ValueOf(copied).Elem().Set(reflect.ValueOf(original).Elem())
	record.Id, record.Created_at, record.Updated_at = activerecord.Id, activerecord.Created_at, activerecord.Updated_at
	record.RelationshipsHolder = maps.Clone(activerecord.RelationshipsHolder)
	record.RelationCounts = maps.Clone(activerecord.RelationCounts)
	record.Pivots, record.Routes = maps.Clone(activerecord.Pivots), activerecord.Routes
	record.storedRow, record.recordedEvents = activerecord.storedRow, nil
	record.with, record.readError = activerecord.with, activerecord.readError
	*holder.record() = record
	return copied
}

func (activerecord *ActiveRecord[T]) ToJson() map[string]any {

	IgnoreStructs := []string{"Creator"}
	flattenStructs := []string{"ActiveRecord", "ParentDB", "SystemFields"}

	// We need this, because dbChild is private in this scope
	v := reflect.ValueOf(*activerecord.ParentDB.dbChild)
	t := reflect.ValueOf(activerecord.SystemFields)

	relations := activerecord.SystemFields.RelationsToJson()

	child := struct_to_map.Struct_to_map(v, IgnoreStructs, flattenStructs, nil)
	systemFields := struct_to_map.Struct_to_map(t, nil, nil, nil)
	maps.Copy(systemFields, child)
	maps.Copy(systemFields, relations)
	return systemFields

}

type ParentDB[T IDB[T]] struct {
	creator   DBCreator // use connection()
	connected sync.Once
	dbChild   *T // any type
	child     T  // what dbChild points at
	with      []string
	withCount []string
	route     string
	callback  Responsehandler
	dbconn    DBTX
	ctx       context.Context
	readError error // why the last Get or First failed, see Err

	// deletedRows are the soft deleted rows the query sees, see soft_delete.go.
	deletedRows deletedRows

	// queryError is why the query can't run at all, see rejectQuery.
	queryError error

	// inCallback is true while the model's callbacks run, see runCallbacks.
	inCallback bool
}

type DataResponse[T any] struct {
	Data    T
	Actions map[string]string
}

type Responsehandler map[string]string

func (parent *ParentDB[T]) GetDriver() IDrivers {
	return parent.connection().Driver
}

func (parent *ParentDB[T]) GetWith() []string {
	return parent.with
}

// AddRoutes gives each row the links of the routes whose names start with prefix,
// in Routes. Their placeholders get the values of the row's columns, or those
// given here for what a row doesn't have:
//
//	User{}.DB(ctx).AddRoutes("users", Responsehandler{"groupId": "1"}).Get()
//
// The links are made as with route.URL. A route that lacks a value gets no link,
// and is logged.
func (parent *ParentDB[T]) AddRoutes(prefix string, callback ...Responsehandler) *ParentDB[T] {
	parent.route = prefix
	if callback != nil {
		parent.callback = callback[0]
	}
	return parent
}

// addRoutes gives the rows their links, see AddRoutes.
func (parent *ParentDB[T]) addRoutes(data []T) []T {
	placeholders := map[string][]string{} // of each route, by its name
	for name, path := range global.GetRouteNamedMap() {
		if strings.HasPrefix(name, parent.route) {
			placeholders[name] = route.Fields(path)
		}
	}

	failures := map[string][]error{} // by the route's name
	for _, row := range data {
		values := map[string]any{}
		for column, value := range row.Values() {
			values[column] = value.Getter()
		}
		for key, value := range parent.callback {
			values[key] = value
		}

		links := map[string]string{}
		for name, fields := range placeholders {
			given := map[string]any{}
			for _, field := range fields {
				if value, found := values[field]; found {
					given[field] = value
				}
			}
			link, err := route.URL(name, given)
			if err != nil {
				failures[name] = append(failures[name], err)
				continue
			}
			links[name] = link
		}
		row.SetRoutes(links)
	}
	for name, errs := range failures {
		slog.WarnContext(parent.ctx, "a route got no link", "route", name, "rows", len(errs), "first error", errs[0])
	}
	return data
}

// Select runs a raw SELECT and returns its rows as maps. Never write a value
// into the query: put a ? there and give the value as an argument. ? works on
// both databases, $1, $2, … only on Postgres.
//
//	rows, err := User{}.DB(ctx).Select("SELECT name FROM users WHERE age > ?", 25)
func (parent *ParentDB[T]) Select(query string, arguments ...any) ([]map[string]any, error) {

	var conn = parent.DbConn()

	if len(arguments) > 0 {
		query = parent.connection().Driver.Rebind_(query)
	}
	rows, err := conn.QueryContext(parent.ctx, query, drivers.InUTC(arguments)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var columns, _ = rows.Columns()
	records := []map[string]any{}

	for rows.Next() {
		var values = make([]any, len(columns))
		for i := range values {
			values[i] = new(any) // create addressable placeholder
		}

		if err := rows.Scan(values[:]...); err != nil {
			return nil, err
		}
		for i, value := range values {
			if value != nil {
				values[i] = *value.(*any)
			}
		}
		record := make(map[string]any, len(columns))
		for i, value := range values {
			record[columns[i]] = value
		}

		records = append(records, record)
	}

	// Check for error during iteration
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return records, nil
}

// With loads the named relations (relation method names) together with the rows
// Get or First returns, with one query per relation. A name that isn't a
// relation gives an error in Err; the rows are still returned.
func (parent *ParentDB[T]) With(relation ...string) T {
	parent.with = append(parent.with, relation...)
	return *parent.dbChild
}

// DbConn is what the model's queries run on: the connection set with
// WithTx/SetDbConn, else the transaction in the model's context (see
// Transaction) when it is on the same database, else the shared pool.
func (parent *ParentDB[T]) DbConn() DBTX {
	if parent.dbconn != nil {
		return parent.dbconn
	}
	pool := parent.connection().Driver.Open(parent.connection().ConnectionString)
	if tx := ctxTx(parent.ctx, pool); tx != nil {
		return tx
	}
	return pool
}

func (parent *ParentDB[T]) SetDbConn(conn DBTX) {
	parent.dbconn = conn
}

// Or is an alternative to the condition right before it, and to nothing else:
//
//	// workspace_id = 1 AND (status = 'open' OR status = 'late')
//	Todo{}.DB(ctx).Where("workspace_id", 1).Where("status", "open").Or("status", "late")
//
// So it never lets rows through that an earlier Where keeps out. Use WhereGroup
// for an alternative to several conditions.
func (parent *ParentDB[T]) Or(column string, value any) T {
	if parent.canSearch(column) {
		parent.connection().Driver.Or_(column, value)
	}
	return *parent.dbChild
}

// WhereGroup puts the conditions that conditions adds to the query in
// parentheses, so they count as one:
//
//	// workspace_id = 1 AND ((status = 'open' AND priority > 3) OR status = 'late')
//	Todo{}.DB(ctx).Where("workspace_id", 1).WhereGroup(func(query *Todo) {
//		query.WhereGroup(func(query *Todo) {
//			query.Where("status", "open").Where("priority", ">", 3)
//		}).Or("status", "late")
//	})
//
// A group without conditions adds nothing.
func (parent *ParentDB[T]) WhereGroup(conditions func(query T)) T {
	return parent.group(conditions, false)
}

// OrGroup is WhereGroup as an alternative to the condition right before it:
//
//	// workspace_id = 1 AND (status = 'late' OR (status = 'open' AND priority > 3))
//	Todo{}.DB(ctx).Where("workspace_id", 1).Where("status", "late").OrGroup(func(query *Todo) {
//		query.Where("status", "open").Where("priority", ">", 3)
//	})
func (parent *ParentDB[T]) OrGroup(conditions func(query T)) T {
	return parent.group(conditions, true)
}

func (parent *ParentDB[T]) group(conditions func(query T), or bool) T {
	parent.connection().Driver.BeginGroup_()
	conditions(*parent.dbChild)
	parent.connection().Driver.EndGroup_(or)
	return *parent.dbChild
}

// WithCount counts the named relations (relation method names, like With)
// for every row Get or First returns, with one grouped query per relation.
// Read the counts with RelationCount:
//
//	todos := Todo{}.DB(ctx).WithCount("Comments").Get()
//	todos[0].RelationCount("Comments")
//
// HasMany, HasManyMorph and BelongsToMany relations can be counted; the
// relation's own Where/WhereIn (and WherePivot) are respected.
func (parent *ParentDB[T]) WithCount(relation ...string) T {
	parent.withCount = append(parent.withCount, relation...)
	return *parent.dbChild
}

// Count is the number of rows the query matches (its Where, WhereIn and Or;
// OrderBy, Limit and OffSet are ignored). It runs in the ctx's transaction
// like the query's other terminators.
//
//	open, err := Todo{}.DB(ctx).Where("completed_at", "").Count()
func (parent *ParentDB[T]) Count() (int64, error) {
	if parent.queryError != nil {
		return 0, parent.queryError
	}
	return parent.queryDriver().Count_(parent.DbConn())
}

// Exists is true when the query matches at least one row (it stops at the
// first).
func (parent *ParentDB[T]) Exists() (bool, error) {
	if parent.queryError != nil {
		return false, parent.queryError
	}
	return parent.queryDriver().Exists_(parent.DbConn())
}

// CountBy is the number of matching rows per value of column (SELECT column,
// COUNT(*) … GROUP BY column). Values with no rows are missing from the map.
//
//	perList, err := Todo{}.DB(ctx).WhereIn("todolist_id", ids).CountBy("todolist_id")
func (parent *ParentDB[T]) CountBy(column string) (map[any]int64, error) {
	if !parent.canSearch(column) || parent.queryError != nil {
		return nil, parent.queryError
	}
	return parent.queryDriver().CountBy_(parent.DbConn(), column)
}

//	param: value can contain maximum 2 values
//
// Ex. Where("id", 2) -> Where id = 2
//
//	Ex. Where("id", ">", 2) -> where id > 2
func (parent *ParentDB[T]) Where(column string, value ...any) T {
	if parent.canSearch(column) {
		parent.connection().Driver.Where_(column, value)
	}
	return *parent.dbChild
}

func (parent *ParentDB[T]) WhereMorph(column string, value ...any) T {
	parent.connection().Driver.Where_(column+"_type", value)
	return *parent.dbChild
}

func (parent *ParentDB[T]) WhereIn(column string, values []any) T {
	if parent.canSearch(column) {
		parent.connection().Driver.WhereIn_(column, values)
	}
	return *parent.dbChild
}

// WhereNull matches the rows where column is NULL. Where(column, nil) never
// matches anything, since nothing equals NULL in SQL.
//
//	open, err := Todo{}.DB(ctx).WhereNull("completed_at").Count()
func (parent *ParentDB[T]) WhereNull(column string) T {
	parent.connection().Driver.WhereNull_(column)
	return *parent.dbChild
}

// WhereNotNull matches the rows where column has a value.
func (parent *ParentDB[T]) WhereNotNull(column string) T {
	parent.connection().Driver.WhereNotNull_(column)
	return *parent.dbChild
}

func (parent *ParentDB[T]) Limit(limit int) T {
	parent.connection().Driver.Limit_(limit)
	return *parent.dbChild
}

func (parent *ParentDB[T]) OffSet(limit int) T {
	parent.connection().Driver.OffSet_(limit)
	return *parent.dbChild
}

func (parent *ParentDB[T]) OrderByDesc(column string) T {
	if parent.canSearch(column) {
		parent.connection().Driver.OrderByDesc_(column)
	}
	return *parent.dbChild
}

func (parent *ParentDB[T]) OrderBy(column string) T {
	if parent.canSearch(column) {
		parent.connection().Driver.OrderBy_(column)
	}
	return *parent.dbChild
}

func (parent *ParentDB[T]) LockForUpdate() T {
	parent.connection().Driver.LockForUpdate_()
	return *parent.dbChild
}

func (parent *ParentDB[T]) SharedLock() T {
	parent.connection().Driver.SharedLock_()
	return *parent.dbChild
}

func (parent *ParentDB[T]) SaveNonGenerics() (IRepository, error) {
	return parent.Save()
}

// Save inserts the model as a new row and fills in its id, created_at and
// updated_at. BeforeSave and BeforeCreate run first (see callbacks.go).
func (parent *ParentDB[T]) Save() (T, error) {
	var _db = parent.DbConn()

	var object = (*parent.dbChild)
	if err := parent.runCallbacks("BeforeSave", "BeforeCreate"); err != nil {
		return object, fmt.Errorf("insert into %s: %w", object.GetTable(), err)
	}
	model, err := parent.rowWriter()
	if err != nil {
		return object, err
	}
	keys, values, err := columnsToSave(model)
	if err != nil {
		return object, fmt.Errorf("insert into %s: %w", object.GetTable(), err)
	}

	returningValues := object.ReturningValues()

	dbResult, err := parent.connection().Driver.Save_(_db, keys, values, returningValues)
	if err != nil {
		return object, err
	}

	var readErrors []error
	for i, value := range returningValues {
		if err := object.SetValue(value, dbResult[i]); err != nil {
			readErrors = append(readErrors, fmt.Errorf("the row was inserted into %s, but its %s couldn't be read: %w", object.GetTable(), value, err))
		}
	}
	model.wrote(keys, values, _db)

	return object, errors.Join(readErrors...)
}

func (parent *ParentDB[T]) WhereNonGeneric(column string, value ...any) IRepository {
	return parent.Where(column, value...)
}

func (parent *ParentDB[T]) WhereInNonGeneric(column string, value []any) IRepository {
	return parent.WhereIn(column, value)
}

func (parent *ParentDB[T]) FirstNonGeneric() ISystemFields {
	return parent.First()
}

func (parent *ParentDB[T]) GetNonGeneric() []IRepository {
	var generics = parent.Get()
	var nonGenerics = []IRepository{}
	for _, val := range generics {
		nonGenerics = append(nonGenerics, val)
	}
	return nonGenerics
}

/*
*
* return first record, if exists, or empty struct. The struct is also empty
* when the query failed: Err tells the two apart.
 */
func (parent *ParentDB[T]) First() T {
	if parent.queryError != nil {
		parent.readError = parent.queryError
		return *parent.dbChild
	}
	var _db = parent.DbConn()

	// Run SELECT query
	var keys = (*parent.dbChild).GetKeys()
	child := *parent.dbChild
	var syskeys = child.Systemcolumns()
	var accKeys = append(keys, syskeys...)

	var values = parent.queryDriver().First_(_db, accKeys)
	parent.readError = parent.connection().Driver.ReadError_()
	if values == nil {
		return *parent.dbChild
	}

	if parent.readError = child.AddDBVal(keys, syskeys, values); parent.readError != nil {
		slog.ErrorContext(parent.ctx, "a value couldn't be read", "error", parent.readError)
	}
	loadedRow(child)

	for _, relation := range parent.with {
		parent.readError = errors.Join(parent.readError, parent.CheckingRelation(child, relation))
	}
	if len(parent.withCount) != 0 {
		parent.readError = errors.Join(parent.readError, parent.loadCounts([]ISystemFields{child}, child))
	}

	if parent.route != "" {
		parent.addRoutes([]T{child})
	}

	return child
}

// CheckingRelation loads the relation relationkey of child. It returns why
// loading failed: there is no such relation, or the database error.
func (parent *ParentDB[T]) CheckingRelation(child T, relationkey string) error {
	return relations.LoadSingle(child, relationkey)
}

// counter is a relation WithCount can count.
type counter interface {
	CountMany(parents []ISystemFields, relationkey string) error
}

// loadCounts counts the WithCount relations of rows, calling the relation
// methods on owner. A relation that can't be counted panics, like a wiring
// mistake; a failing count query is logged, leaves the counts at 0 and is
// returned.
func (parent *ParentDB[T]) loadCounts(rows []ISystemFields, owner T) error {
	var countError error
	for _, name := range parent.withCount {
		method := reflect.ValueOf(owner).MethodByName(name)
		if !method.IsValid() || method.Type().NumIn() != 0 || method.Type().NumOut() == 0 {
			panic(fmt.Sprintf("db: WithCount(%q): %T has no relation method %s()", name, owner, name))
		}
		relation, ok := method.Call(nil)[0].Interface().(counter)
		if !ok {
			panic(fmt.Sprintf("db: WithCount(%q): the relation can't be counted (HasMany, HasManyMorph and BelongsToMany can)", name))
		}
		if err := relation.CountMany(rows, name); err != nil {
			slog.Error("counting a relation failed", "relation", name, "error", err)
			countError = errors.Join(countError, fmt.Errorf("db: WithCount(%q): %w", name, err))
		}
	}
	return countError
}

// CheckingRelationForMany is CheckingRelation for many rows, with one query.
func (parent *ParentDB[T]) CheckingRelationForMany(childs []ISystemFields, relationkey string) error {
	return relations.LoadMany(*parent.dbChild, childs, relationkey)
}

// Err is why the last Get, First or pagination of this query failed, or nil. A
// failed query looks like one without rows, so ask Err when the difference
// matters. No rows is not an error. Failing With and WithCount queries are
// included, also a name With doesn't find, and so are values that couldn't be
// read (the rows are still returned).
//
//	query := Todo{}.DB(ctx).Where("status", "open")
//	todos := query.Get()
//	if err := query.Err(); err != nil {
//		return err
//	}
//
// First returns the model it was called on, so there it can be asked directly:
//
//	todo := Todo{}.DB(ctx).Where("id", id).First()
//	if err := todo.Err(); err != nil {
//		return err
//	}
func (parent *ParentDB[T]) Err() error {
	return parent.readError
}

// Get returns the rows the query matches. The list is also empty when the
// query failed: see Err.
func (parent *ParentDB[T]) Get() Collection[T] {
	if parent.queryError != nil {
		parent.readError = parent.queryError
		return Collection[T]{}
	}

	var _db = parent.DbConn()

	child := parent.newRow()
	var keys = child.GetKeys()
	var syskeys = child.Systemcolumns()
	var accKeys = append(keys, syskeys...)

	var allvalues = parent.queryDriver().Get_(_db, accKeys)
	parent.readError = parent.connection().Driver.ReadError_()
	var rowErrors []error
	var mylist = make([]T, 0, len(allvalues))
	result := make([]ISystemFields, len(allvalues))

	for i, values := range allvalues {

		var object = parent.newRow()
		if err := object.AddDBVal(keys, syskeys, values); err != nil {
			rowErrors = append(rowErrors, fmt.Errorf("row with id %v: %w", object.PrimaryKey(), err))
		}
		loadedRow(object)
		result[i] = object
		mylist = append(mylist, object)
	}

	if len(rowErrors) > 0 {
		slog.ErrorContext(parent.ctx, "values couldn't be read", "rows", len(rowErrors), "first error", rowErrors[0])
	}
	parent.readError = errors.Join(append(rowErrors, parent.readError)...)

	if len(result) != 0 && len(parent.with) != 0 {
		for _, value := range parent.with {
			parent.readError = errors.Join(parent.readError, parent.CheckingRelationForMany(result, value))
		}
	}
	if len(result) != 0 && len(parent.withCount) != 0 {
		parent.readError = errors.Join(parent.readError, parent.loadCounts(result, *parent.dbChild))
	}

	if parent.route != "" {
		parent.addRoutes(mylist)
	}

	return mylist
}

// newRow is an empty model for a row the query found. It is in the query's
// transaction and runs on the query's connection.
func (parent *ParentDB[T]) newRow() T {
	row := (*parent.dbChild).DB(parent.GetCtx())
	if _, inTransaction := parent.dbconn.(*sql.Tx); parent.dbconn != nil && !inTransaction {
		if connected, ok := any(row).(interface{ SetDbConn(DBTX) }); ok {
			connected.SetDbConn(parent.dbconn)
		}
	}
	return row
}

// writeDriver is a driver for writing the model's own row. The query the model
// was loaded with keeps its conditions, and they must not decide which rows an
// Update or Delete of the loaded model hits.
func (parent *ParentDB[T]) writeDriver() IDrivers {
	driver := parent.connection().Driver.Clone()
	driver.SetTable((*parent.dbChild).GetTable())
	return driver
}

// Update writes the columns that were changed since the model was loaded or
// last written to its own row (WHERE id = …), no matter which conditions it was
// loaded with. What someone else has changed in the row's other columns is kept.
// A model that wasn't loaded has all its columns written. updated_at is always
// written. BeforeSave and BeforeUpdate run first (see callbacks.go).
//
// When the row doesn't exist, errors.Is(err, sql.ErrNoRows) is true.
func (parent *ParentDB[T]) Update() error {

	child := *parent.dbChild
	var _db = parent.DbConn()
	if err := parent.runCallbacks("BeforeSave", "BeforeUpdate"); err != nil {
		return fmt.Errorf("update %s: %w", child.GetTable(), err)
	}
	model, err := parent.rowWriter()
	if err != nil {
		return err
	}
	columns, values, err := columnsToUpdate(model)
	if err != nil {
		return fmt.Errorf("update %s: %w", child.GetTable(), err)
	}
	update := func() error {
		return parent.updateRow(append(slices.Clone(columns), "updated_at"), append(slices.Clone(values), time.Now()))
	}
	if indexes, err := parent.searchIndexes(columns...); err != nil {
		return fmt.Errorf("update %s: %w", child.GetTable(), err)
	} else if len(indexes) > 0 && child.PrimaryKey() != nil {
		err = parent.atomically(func(conn DBTX) error {
			if _, err := parent.leaveBlocks(conn, indexes, parent.writeDriver().Where_("id", []any{child.PrimaryKey()})); err != nil {
				return fmt.Errorf("update %s: %w", child.GetTable(), err)
			}
			return update()
		})
		if err != nil {
			return err
		}
	} else if err := update(); err != nil {
		return err
	}
	model.wrote(columns, values, _db)
	return nil
}

// updateRow writes columns to the model's own row.
func (parent *ParentDB[T]) updateRow(columns []string, values []any) error {
	child := *parent.dbChild
	id := child.PrimaryKey()
	if id == nil {
		return fmt.Errorf("update %s: the model has no id, so it isn't a row: %w", child.GetTable(), sql.ErrNoRows)
	}
	return parent.writeDriver().Where_("id", []any{id}).Update_(parent.DbConn(), columns, values)
}

func (parent *ParentDB[T]) rowWriter() (rowWriter, error) {
	model, ok := any(*parent.dbChild).(rowWriter)
	if !ok {
		return nil, fmt.Errorf("db: %T doesn't embed ActiveRecord", *parent.dbChild)
	}
	return model, nil
}

// Delete deletes the model's own row, no matter which conditions it was loaded
// with. BeforeDelete runs first (see callbacks.go). On a query that isn't a
// loaded model (it has no id), it deletes every row the conditions match, up to
// its Limit, and no callbacks run. Without conditions that would be the whole
// table, so then it is an error.
//
// A model with a SoftDelete column keeps its rows and only marks them as
// deleted: see soft_delete.go, and ForceDelete.
func (parent *ParentDB[T]) Delete() error {
	if err := parent.checkDelete(); err != nil {
		return err
	}
	if column, ok := parent.softDeleteColumn(); ok {
		return parent.softDelete(column)
	}
	return parent.forceDelete()
}

// checkDelete is an error when a delete would hit the whole table. An empty
// model looks like a query without conditions, such as the Item of a relation
// that With didn't load.
func (parent *ParentDB[T]) checkDelete() error {
	child := *parent.dbChild
	if child.PrimaryKey() != nil || parent.queryError != nil || parent.deletedRows == onlyDeleted || parent.connection().Driver.IsLimited_() {
		return nil
	}
	return fmt.Errorf("delete from %s: the model has no id and the query has no conditions, so it would delete every row", child.GetTable())
}

// ForceDelete is Delete, but the rows are removed from the database also when
// the model has a SoftDelete column.
func (parent *ParentDB[T]) ForceDelete() error {
	if err := parent.checkDelete(); err != nil {
		return err
	}
	return parent.forceDelete()
}

func (parent *ParentDB[T]) forceDelete() error {
	child := *parent.dbChild
	if child.PrimaryKey() == nil && parent.queryError != nil {
		return parent.queryError
	}
	indexes, err := parent.searchIndexes(child.GetKeys()...)
	if err != nil {
		return fmt.Errorf("delete from %s: %w", child.GetTable(), err)
	}
	if child.PrimaryKey() == nil {
		if len(indexes) > 0 {
			return parent.deleteSearched(indexes, parent.queryDriver())
		}
		return parent.queryDriver().Delete_(parent.DbConn(), nil)
	}
	if err := parent.runCallbacks("BeforeDelete"); err != nil {
		return fmt.Errorf("delete from %s: %w", child.GetTable(), err)
	}
	if len(indexes) > 0 {
		return parent.deleteSearched(indexes, parent.writeDriver().Where_("id", []any{child.PrimaryKey()}))
	}
	return parent.writeDriver().Delete_(parent.DbConn(), child.PrimaryKey())
}

// Transaction runs fn in a transaction and hands it the *sql.Tx; the model's
// own connection is set to the tx while fn runs. It is db.Transaction on the
// model's database with the model's context: inside a transaction that
// context already carries, fn joins it, and only the outermost one commits or
// rolls back (an error, or a panic, rolls back).
//
// Deprecated: use db.Transaction(ctx, fn). Models made with DB(ctx) inside fn
// join the transaction without WithTx, and raw SQL runs on db.Conn(ctx).
func (parent *ParentDB[T]) Transaction(fn func(tx *sql.Tx) error) error {
	pool := parent.connection().Driver.Open(parent.connection().ConnectionString) // shared pool
	return transactionOn(parent.ctx, pool, func(ctx context.Context) error {
		tx := TxFrom(ctx)
		oldConnection, oldContext := parent.dbconn, parent.ctx
		parent.dbconn, parent.ctx = tx, ctx
		defer func() { parent.dbconn, parent.ctx = oldConnection, oldContext }()
		return fn(tx)
	})
}

// WithTx sets a transaction on the model and returns it for chaining.
// Use this inside a Transaction callback to attach the tx to other models. The
// rows the model finds and its relations are in the transaction too.
func (parent *ParentDB[T]) WithTx(tx *sql.Tx) T {
	parent.dbconn = tx
	return *parent.dbChild
}

// GetCtx is the context the model was made with. After WithTx it carries that
// transaction, so what is made with it joins.
func (parent *ParentDB[T]) GetCtx() context.Context {
	tx, ok := parent.dbconn.(*sql.Tx)
	if !ok || tx == nil || tx == TxFrom(parent.ctx) {
		return parent.ctx
	}
	ctx := parent.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	pool := parent.connection().Driver.Open(parent.connection().ConnectionString)
	return context.WithValue(ctx, txKey{}, txState{tx: tx, pool: pool})
}

/*
* Setting up model to use default db connection defined in env
 */
func CreateORM[T IDB[T]](ctx context.Context, model T) *ParentDB[T] {
	return createParent(ctx, model, DBCreator{})
}

/*
*  Allow the model to connect to another and default database in runtime
 */
func CreateORMWithCustomDB[T IDB[T]](ctx context.Context, model T, dbCreator DBCreator) *ParentDB[T] {
	return createParent(ctx, model, dbCreator)
}

/*
* Create the model
 */
func createParent[T IDB[T]](ctx context.Context, model T, dbCreator DBCreator) *ParentDB[T] {
	parent := &ParentDB[T]{creator: dbCreator, child: model, ctx: ctx}
	parent.dbChild = &parent.child
	if holder, ok := any(model).(interface{ setConnector(connector) }); ok {
		holder.setConnector(parent)
	} else {
		model.SetSelf(parent.copySelf)
		model.SetDBConnection(parent.connection())
	}
	return parent
}

// copySelf is a new query of the same model, on the same connection.
func (parent *ParentDB[T]) copySelf() IRepository {
	model := *parent.dbChild
	newModel := model.DB(parent.ctx)
	newModel.SetDBConnection(parent.connection())
	newModel.With(model.GetWith()...)
	if copied, ok := any(newModel).(deletedRowsCopier); ok {
		copied.copyDeletedRows(model)
	}
	return newModel
}

// connection is the database and the driver with the query's conditions. It is
// made the first time it is needed: every row Get returns is a model of its
// own, and most of them are only read.
func (parent *ParentDB[T]) connection() DBCreator {
	parent.connected.Do(func() {
		if parent.creator.Driver == nil {
			parent.creator = drivers.DefaultDBConnection(parent.ctx)
		}
		parent.creator.Driver.SetTable((*parent.dbChild).GetTable())
		parent.setScope(parent.creator.Driver) // relations also use the driver directly
	})
	return parent.creator
}
