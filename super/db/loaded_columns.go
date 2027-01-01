package db

import (
	"bytes"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	types "github.com/nicklasjeppesen/going_internal/super/db/types"
)

// What the row holds.
//
// A model remembers what its row held when it was loaded or written, so Update
// only writes the columns that were changed since. Someone else's change to
// another column of the same row is then kept. The memory also covers what a
// property can't show:
//
//   - NULL is read as the property's zero value ("" or 0). It stays NULL until
//     the property is changed.
//   - A value that couldn't be read leaves the property as it was. Update
//     returns an error until the property is changed.
//
// When the model can't know what the row holds, the column is written:
//
//   - The model wasn't loaded: Update writes every column.
//   - The column was written in a transaction. It could be rolled back, and
//     then the row doesn't hold the value after all.

// storedRow is what a row is known to hold. Copies of the model share it, since
// they are the same row: after todo.DB(ctx).Update() the original knows too.
type storedRow struct {
	mutex   sync.Mutex
	id      any
	columns storedColumns

	// Most columns are read into a property of the type they have. Then what the
	// property was written as is the value from the database, so nothing is made
	// for them: bit n of asRead is set when keys[n] is such a column, with values[n].
	asRead uint64
	keys   []string // shared by the rows of the query
	values []any    // pointers to an any, as AddDBVal gets them
}

// storedColumns is a list and not a map: one is made for every row that is
// read, and a table has few columns.
type storedColumns []namedColumn

type namedColumn struct {
	name string
	storedColumn
}

func (columns storedColumns) index(name string) int {
	return slices.IndexFunc(columns, func(column namedColumn) bool { return column.name == name })
}

// storedColumn is one column of it. A column that is missing isn't known.
type storedColumn struct {
	property  writtenValue // what the property was written as when the row held this
	isNull    bool
	readError error // why the value couldn't be read

	// encrypted is the text in an Encrypted or BlindIndex column. It can be out
	// of date although the property is the same: made with an older key, or
	// missing because the index was added later.
	encrypted string
}

func (row *storedRow) column(name string) (storedColumn, bool) {
	if row == nil {
		return storedColumn{}, false
	}
	row.mutex.Lock()
	defer row.mutex.Unlock()
	if index := row.columns.index(name); index >= 0 {
		return row.columns[index].storedColumn, true
	}
	if index := slices.Index(row.keys, name); index >= 0 && index < 64 && row.asRead&(1<<index) != 0 {
		return storedColumn{property: writtenValue{value: *(row.values[index].(*any))}}, true
	}
	return storedColumn{}, false
}

// writtenValue is what a property is written as, or why it can't be.
type writtenValue struct {
	value any
	err   error
}

func (written writtenValue) equals(other writtenValue) bool {
	return reflect.DeepEqual(written.value, other.value) && fmt.Sprint(written.err) == fmt.Sprint(other.err)
}

// currentValue is what the column's property is written as now: a copy, which
// doesn't change with the property. ok is false when there is no telling.
func (dbsys *SystemFields) currentValue(column string) (current writtenValue, ok bool) {
	value, err := any(nil), error(nil)
	if encrypted, isEncrypted := dbsys.Columns[column].(interface{ currentValue() any }); isEncrypted {
		value = encrypted.currentValue() // encrypting it twice gives two different values
	} else {
		value, err = dbsys.Value(column)
	}
	if err != nil {
		return writtenValue{err: err}, true
	}
	// What database/sql makes of it, such as the text of a pq.Array.
	value, err = driver.DefaultParameterConverter.ConvertValue(value)
	if err != nil {
		return writtenValue{}, false
	}
	if text, isBytes := value.([]byte); isBytes {
		value = bytes.Clone(text)
	}
	return writtenValue{value: value}, true
}

// storedAs is the column as it is now, when the database holds value.
func (dbsys *SystemFields) storedAs(column string, value any, readError error) (storedColumn, bool) {
	stored := storedColumn{isNull: value == nil, readError: readError}
	switch dbsys.Columns[column].(type) {
	case encryptedField, indexField:
		if value != nil {
			_ = assign(&stored.encrypted, value) // what isn't text isn't encrypted either
		}
	}
	current, ok := dbsys.currentValue(column)
	stored.property = current
	return stored, ok
}

// unchangedColumn is what the row holds, when the property hasn't been changed
// since.
func (dbsys *SystemFields) unchangedColumn(column string) (storedColumn, bool) {
	stored, known := dbsys.storedRow.column(column)
	if !known {
		return storedColumn{}, false
	}
	current, ok := dbsys.currentValue(column)
	return stored, ok && stored.property.equals(current)
}

// ─── Writing ─────────────────────────────────────────────────────────────────

// columnToWrite is the value Save writes for column.
func (dbsys *SystemFields) columnToWrite(column string) (any, error) {
	if index, ok := dbsys.Columns[column].(indexField); ok {
		return dbsys.indexToWrite(column, index)
	}
	if _, ok := dbsys.Columns[column].(searchIndexField); ok {
		_, err := dbsys.searchIndex(column)
		return nil, err // PackSearchIndexes puts the row in a block
	}
	if stored, unchanged := dbsys.unchangedColumn(column); unchanged {
		if stored.readError != nil {
			return nil, fmt.Errorf("its value couldn't be read and would be lost: %w", stored.readError)
		}
		if stored.isNull {
			return nil, nil
		}
	}
	return dbsys.Value(column)
}

// columnToUpdate is columnToWrite for Update: changed is false when the row
// already holds the value.
func (dbsys *SystemFields) columnToUpdate(column string) (value any, changed bool, err error) {
	if index, ok := dbsys.Columns[column].(indexField); ok {
		value, err := dbsys.indexToWrite(column, index)
		stored, known := dbsys.storedRow.column(column)
		text, _ := value.(string)
		return value, !known || stored.isNull != (value == nil) || stored.encrypted != text, err
	}
	if _, ok := dbsys.Columns[column].(searchIndexField); ok {
		index, err := dbsys.searchIndex(column)
		return nil, err == nil && dbsys.isSearchedChanged(index), err
	}
	stored, unchanged := dbsys.unchangedColumn(column)
	if unchanged && stored.readError == nil && !(dbsys.isEncrypted(column) && hasOldKey(stored)) {
		return nil, false, nil
	}
	value, err = dbsys.columnToWrite(column)
	return value, true, err
}

func (dbsys *SystemFields) isEncrypted(column string) bool {
	_, ok := dbsys.Columns[column].(encryptedField)
	return ok
}

// hasOldKey is true when an encrypted value should be encrypted again with the
// first key of DB_ENCRYPTION_KEYS. Then the old key can be removed once every
// row has been updated.
func hasOldKey(stored storedColumn) bool {
	if stored.isNull {
		return false
	}
	keys, err := encryptionKeys()
	return err == nil && !strings.HasPrefix(stored.encrypted, encryptionVersion+":"+keys[0].id+":")
}

// rowWriter is a model that embeds ActiveRecord.
type rowWriter interface {
	GetKeys() []string
	columnToWrite(column string) (any, error)
	columnToUpdate(column string) (any, bool, error)
	rowIsKnown() bool
	wrote(columns []string, values []any, connection types.DBTX)
}

// columnsToSave are the columns Save writes, all of them, and their values. The
// error names every column that can't be written.
func columnsToSave(model rowWriter) ([]string, []any, error) {
	return columnsToWrite(model, func(column string) (any, bool, error) {
		value, err := model.columnToWrite(column)
		return value, true, err
	})
}

// columnsToUpdate are the columns Update writes, the changed ones, and their
// values.
func columnsToUpdate(model rowWriter) ([]string, []any, error) {
	if !model.rowIsKnown() {
		return columnsToSave(model)
	}
	return columnsToWrite(model, model.columnToUpdate)
}

func columnsToWrite(model rowWriter, valueOf func(column string) (any, bool, error)) ([]string, []any, error) {
	var columns []string
	var values []any
	var writeErrors []error
	for _, column := range model.GetKeys() {
		value, write, err := valueOf(column)
		if err != nil {
			writeErrors = append(writeErrors, fmt.Errorf("column %s: %w", column, err))
		}
		if write {
			columns, values = append(columns, column), append(values, value)
		}
	}
	return columns, values, errors.Join(writeErrors...)
}

// ─── Remembering ─────────────────────────────────────────────────────────────

// rowIsKnown is false when the model wasn't loaded, or has got another id since.
func (dbsys *SystemFields) rowIsKnown() bool {
	return dbsys.storedRow != nil && dbsys.storedRow.id == dbsys.PrimaryKey()
}

// wrote remembers that the model's row now holds values, or, when they were
// written in a transaction, that it may.
func (dbsys *SystemFields) wrote(columns []string, values []any, connection types.DBTX) {
	if !dbsys.rowIsKnown() {
		dbsys.storedRow = &storedRow{id: dbsys.PrimaryKey(), columns: storedColumns{}}
	}
	_, committed := connection.(*sql.DB)

	var written storedColumns
	for index, column := range columns {
		if stored, ok := dbsys.storedAs(column, values[index], nil); ok && committed {
			written = append(written, namedColumn{column, stored})
		}
	}
	row := dbsys.storedRow
	row.mutex.Lock()
	defer row.mutex.Unlock()
	row.columns = slices.DeleteFunc(row.columns, func(stored namedColumn) bool {
		return slices.Contains(columns, stored.name)
	})
	row.columns = append(row.columns, written...)
	for index, key := range row.keys {
		if index < 64 && slices.Contains(columns, key) {
			row.asRead &^= 1 << index
		}
	}
}
