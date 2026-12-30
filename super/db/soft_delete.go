package db

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	types "github.com/nicklasjeppesen/going_internal/super/db/types"
)

// Soft delete.
//
// A model with a SoftDelete column keeps its deleted rows, with the time they
// were deleted:
//
//	DeletedAt *time.Time
//
//	"deleted_at": SoftDelete(&todo.DeletedAt),
//
// The column must allow NULL, which means not deleted. Everything that reads
// through the model leaves deleted rows out: Get, First, Count, Exists, CountBy
// and pagination, and relations to the model. Raw SQL doesn't.
//
//	todo.Delete()                                     // marks the row as deleted
//	Todo{}.DB(ctx).Where("project_id", 1).Delete()    // marks every row it matches
//	Todo{}.DB(ctx).WithDeleted().Get()                // the deleted ones too
//	Todo{}.DB(ctx).OnlyDeleted().Get()                // only them
//	todo.Restore()                                    // not deleted after all
//	todo.ForceDelete()                                // removes the row
//
// A UNIQUE column still counts deleted rows. Use a partial index when a deleted
// row's value may be used again: CREATE UNIQUE INDEX … WHERE deleted_at IS NULL.

type softDeleteCast struct{ nullableCast[time.Time] }

func (softDeleteCast) softDelete() {}

// SoftDelete maps the property to the column that tells when a row was deleted,
// and makes Delete set it instead of removing the row.
func SoftDelete(field **time.Time) Cast {
	return softDeleteCast{nullableCast[time.Time]{field}}
}

// deletedRows is which soft deleted rows a query sees.
type deletedRows int

const (
	withoutDeleted deletedRows = iota
	withDeleted
	onlyDeleted
)

// deletedColumn is the model's SoftDelete column.
func (dbsys *SystemFields) deletedColumn() (string, bool) {
	return dbsys.columnOf(func(mapped any) bool {
		_, ok := mapped.(interface{ softDelete() })
		return ok
	})
}

func (parent *ParentDB[T]) softDeleteColumn() (string, bool) {
	model, ok := any(*parent.dbChild).(interface{ deletedColumn() (string, bool) })
	if !ok {
		return "", false
	}
	return model.deletedColumn()
}

// queryDriver is the driver with the query's conditions, and the one that
// leaves out deleted rows.
func (parent *ParentDB[T]) queryDriver() types.IDrivers {
	driver := parent.connection().Driver
	parent.setScope(driver)
	return driver
}

func (parent *ParentDB[T]) setScope(driver types.IDrivers) {
	if column, ok := parent.softDeleteColumn(); ok {
		driver.SetScope_(map[deletedRows]string{
			withoutDeleted: column + " IS NULL",
			withDeleted:    "",
			onlyDeleted:    column + " IS NOT NULL",
		}[parent.deletedRows])
	}
}

// WithDeleted makes the query see soft deleted rows too.
func (parent *ParentDB[T]) WithDeleted() T {
	return parent.showDeleted("WithDeleted", withDeleted)
}

// OnlyDeleted makes the query see nothing but soft deleted rows.
func (parent *ParentDB[T]) OnlyDeleted() T {
	return parent.showDeleted("OnlyDeleted", onlyDeleted)
}

func (parent *ParentDB[T]) showDeleted(name string, rows deletedRows) T {
	if _, ok := parent.softDeleteColumn(); !ok {
		parent.rejectQuery(fmt.Errorf("db: %s: %w", name, parent.noSoftDelete()))
		return *parent.dbChild
	}
	parent.deletedRows = rows
	parent.queryDriver()
	return *parent.dbChild
}

func (parent *ParentDB[T]) noSoftDelete() error {
	return fmt.Errorf("%T has no SoftDelete column", *parent.dbChild)
}

// deletedRowsCopier keeps WithDeleted when a relation copies its model.
type deletedRowsCopier interface{ copyDeletedRows(from any) }

func (parent *ParentDB[T]) copyDeletedRows(from any) {
	if model, ok := from.(interface{ seenDeletedRows() deletedRows }); ok && model.seenDeletedRows() != parent.deletedRows {
		parent.deletedRows = model.seenDeletedRows()
		parent.queryDriver()
	}
}

func (parent *ParentDB[T]) seenDeletedRows() deletedRows { return parent.deletedRows }

// softDelete marks the model's own row as deleted, or every row the query
// matches when it isn't a loaded model.
func (parent *ParentDB[T]) softDelete(column string) error {
	child := *parent.dbChild
	now := time.Now()
	if child.PrimaryKey() == nil {
		if parent.queryError != nil {
			return parent.queryError
		}
		return ignoreNoRows(parent.queryDriver().Update_(parent.DbConn(), []string{column, "updated_at"}, []any{now, now}))
	}
	if err := parent.runCallbacks("BeforeDelete"); err != nil {
		return fmt.Errorf("delete from %s: %w", child.GetTable(), err)
	}
	// A row that is already deleted keeps its time.
	driver := parent.writeDriver().WhereNull_(column).Where_("id", []any{child.PrimaryKey()})
	if err := ignoreNoRows(driver.Update_(parent.DbConn(), []string{column, "updated_at"}, []any{now, now})); err != nil {
		return err
	}
	return parent.setDeleted(column, now)
}

// Restore makes a soft deleted row not deleted. On a query that isn't a loaded
// model it restores every deleted row the conditions match. It runs no
// callbacks.
func (parent *ParentDB[T]) Restore() error {
	child := *parent.dbChild
	column, ok := parent.softDeleteColumn()
	if !ok {
		return fmt.Errorf("db: Restore: %w", parent.noSoftDelete())
	}
	columns, values := []string{column, "updated_at"}, []any{nil, time.Now()}
	if child.PrimaryKey() == nil {
		if parent.queryError != nil {
			return parent.queryError
		}
		parent.deletedRows = onlyDeleted
		return ignoreNoRows(parent.queryDriver().Update_(parent.DbConn(), columns, values))
	}
	if err := parent.updateRow(columns, values); err != nil {
		return err
	}
	return parent.setDeleted(column, nil)
}

// setDeleted sets the model's own property to what its row now holds.
func (parent *ParentDB[T]) setDeleted(column string, value any) error {
	model, err := parent.rowWriter()
	if err != nil {
		return err
	}
	if err := (*parent.dbChild).SetValue(column, value); err != nil {
		return err
	}
	if model.rowIsKnown() {
		model.wrote([]string{column}, []any{value}, parent.DbConn())
	}
	return nil
}

// ignoreNoRows is for a write where nothing to do is fine.
func ignoreNoRows(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}
