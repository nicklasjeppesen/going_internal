package db

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
)

// What was loaded.
//
// Update writes every column, so a column whose value the property can't show
// would be overwritten by an Update that was about something else:
//
//   - NULL is read as the property's zero value ("" or 0). It is written as
//     NULL until the property is changed.
//   - A value a cast couldn't read leaves the property as it was. Update
//     returns an error until the property is changed.
//
// The model therefore remembers those columns, and what the property would have
// been written as right after the row was loaded.

// loadedColumn is one such column.
type loadedColumn struct {
	written   writtenValue // what the property was worth when the row was loaded
	readError error        // why the value couldn't be read, or nil for NULL
}

// writtenValue is what a property is written as, or why it can't be.
type writtenValue struct {
	value any
	err   error
}

func (written writtenValue) equals(other writtenValue) bool {
	return reflect.DeepEqual(written.value, other.value) && fmt.Sprint(written.err) == fmt.Sprint(other.err)
}

// columnsToWrite are the values Save and Update write for columns, or an error
// that names every column that can't be written.
func columnsToWrite(model any, columns []string) ([]any, error) {
	row, ok := model.(interface{ columnToWrite(string) (any, error) })
	if !ok {
		return nil, fmt.Errorf("db: %T doesn't embed ActiveRecord", model)
	}
	values := make([]any, len(columns))
	var writeErrors []error
	for index, column := range columns {
		value, err := row.columnToWrite(column)
		if err != nil {
			writeErrors = append(writeErrors, fmt.Errorf("column %s: %w", column, err))
		}
		values[index] = value
	}
	return values, errors.Join(writeErrors...)
}

// writtenRow tells the model that its columns have been written.
func writtenRow(model any) {
	if row, ok := model.(interface{ forgetChangedColumns() }); ok {
		row.forgetChangedColumns()
	}
}

func (dbsys *SystemFields) columnToWrite(column string) (any, error) {
	if index, ok := dbsys.Columns[column].(indexField); ok {
		return dbsys.indexToWrite(column, index)
	}
	if loaded, unchanged := dbsys.unchangedColumn(column); unchanged {
		if loaded.readError != nil {
			return nil, fmt.Errorf("its value couldn't be read and would be lost: %w", loaded.readError)
		}
		return nil, nil
	}
	return dbsys.Value(column)
}

// currentValue is what tells whether the column's property has been changed:
// the value it is written as, unless the cast has a better one.
func (dbsys *SystemFields) currentValue(column string) writtenValue {
	if cast, ok := dbsys.Columns[column].(interface{ currentValue() any }); ok {
		return writtenValue{value: cast.currentValue()}
	}
	value, err := dbsys.Value(column)
	return writtenValue{value, err}
}

// loadedAs is the column as it is now, just after it was loaded.
func (dbsys *SystemFields) loadedAs(column string, readError error) loadedColumn {
	return loadedColumn{written: dbsys.currentValue(column), readError: readError}
}

// unchangedColumn is the remembered column when its property hasn't been
// changed since the row was loaded.
func (dbsys *SystemFields) unchangedColumn(column string) (loadedColumn, bool) {
	loaded, ok := dbsys.loadedColumns[column]
	if !ok {
		return loadedColumn{}, false
	}
	return loaded, loaded.written.equals(dbsys.currentValue(column))
}

// forgetChangedColumns forgets the columns that now hold a value, so setting
// the property back to its zero value later writes the zero value and not NULL.
func (dbsys *SystemFields) forgetChangedColumns() {
	loadedColumns := maps.Clone(dbsys.loadedColumns)
	maps.DeleteFunc(loadedColumns, func(column string, _ loadedColumn) bool {
		_, unchanged := dbsys.unchangedColumn(column)
		return !unchanged
	})
	dbsys.loadedColumns = loadedColumns
}
