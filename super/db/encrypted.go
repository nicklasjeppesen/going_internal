package db

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
)

// columnCast is a cast that depends on which column it is for.
type columnCast interface {
	Cast
	forColumn(table, column string) Cast
}

// mapping is what Columns maps column to, with a cast told its column.
func (dbsys *SystemFields) mapping(column string) any {
	mapped := dbsys.Columns[column]
	if cast, ok := mapped.(columnCast); ok {
		return cast.forColumn(dbsys.Table, column)
	}
	return mapped
}

// ─── Encrypted ───────────────────────────────────────────────────────────────

// encryptedField is an Encrypted cast of any type.
type encryptedField interface {
	Cast
	encryptedProperty() any // the pointer to the property
}

type encryptedCast[T ~string] struct {
	field         *T
	table, column string
}

// Encrypted stores a text encrypted, in a TEXT column. The property holds the
// plain text, so keep it out of ToJson with `json:"-"` when it is secret there
// too. The keys are in DB_ENCRYPTION_KEYS.
//
// The database can't search or sort an encrypted column. Add a BlindIndex to find
// the rows with exactly a value (WhereEncrypted), or a SearchIndex to find those
// with a word or a part of one in the text (SearchEncrypted). The value is bound
// to its table and column, so renaming either makes the stored values unreadable.
//
//	"cpr":       Encrypted(&user.Cpr),
//	"cpr_index": BlindIndex(&user.Cpr),
func Encrypted[T ~string](field *T) Cast {
	return encryptedCast[T]{field: field}
}

func (cast encryptedCast[T]) forColumn(table, column string) Cast {
	return encryptedCast[T]{cast.field, table, column}
}

func (cast encryptedCast[T]) encryptedProperty() any { return cast.field }

// currentValue is the plain text: encrypting it twice gives two different values.
func (cast encryptedCast[T]) currentValue() any { return string(*cast.field) }

func (cast encryptedCast[T]) ToDatabase() (any, error) {
	if cast.column == "" {
		return nil, errors.New("Encrypted only works in a model's Columns")
	}
	stored, err := encrypt(cast.table, cast.column, string(*cast.field))
	if err != nil {
		return nil, err
	}
	return stored, nil
}

func (cast encryptedCast[T]) FromDatabase(value any) error {
	if cast.column == "" {
		return errors.New("Encrypted only works in a model's Columns")
	}
	if value == nil {
		*cast.field = ""
		return nil
	}
	var stored string
	if err := assign(&stored, value); err != nil {
		return err
	}
	text, err := decrypt(cast.table, cast.column, stored)
	if err != nil {
		return err
	}
	*cast.field = T(text)
	return nil
}

// ─── BlindIndex ──────────────────────────────────────────────────────────────

// indexField is a BlindIndex cast of any type.
type indexField interface {
	Cast
	indexedProperty() any // the pointer to the property
}

type blindIndexCast[T ~string] struct {
	field         *T
	table, column string
}

// BlindIndex stores an HMAC of the property that an Encrypted column also maps,
// so WhereEncrypted can find it. It is only written, never read back. Give the
// column an index in the database, and let it be NULL: an empty text has none.
//
// Whoever reads the database can see which rows have the same value. Don't use
// it for something with few possible values, such as a gender or a yes/no.
func BlindIndex[T ~string](field *T) Cast {
	return blindIndexCast[T]{field: field}
}

func (cast blindIndexCast[T]) forColumn(table, column string) Cast {
	return blindIndexCast[T]{cast.field, table, column}
}

func (cast blindIndexCast[T]) indexedProperty() any { return cast.field }

func (cast blindIndexCast[T]) ToDatabase() (any, error) {
	if cast.column == "" {
		return nil, errors.New("BlindIndex only works in a model's Columns")
	}
	if *cast.field == "" {
		return nil, nil
	}
	keys, err := encryptionKeys()
	if err != nil {
		return nil, err
	}
	return keys[0].blindIndex(cast.table, cast.column, string(*cast.field)), nil
}

func (cast blindIndexCast[T]) FromDatabase(any) error { return nil }

// indexToWrite is the value to write for a BlindIndex column. It follows the
// Encrypted column: NULL when that stays NULL, and an error when that couldn't
// be read, since the property then doesn't hold the row's value.
func (dbsys *SystemFields) indexToWrite(column string, index indexField) (any, error) {
	encrypted, ok := dbsys.columnOf(func(mapped any) bool {
		field, ok := mapped.(encryptedField)
		return ok && field.encryptedProperty() == index.indexedProperty()
	})
	if !ok {
		return nil, errors.New("BlindIndex needs an Encrypted column for the same property")
	}
	if stored, unchanged := dbsys.unchangedColumn(encrypted); unchanged {
		if stored.readError != nil {
			return nil, fmt.Errorf("column %s couldn't be read: %w", encrypted, stored.readError)
		}
		if stored.isNull {
			return nil, nil
		}
	}
	return dbsys.Value(column)
}

// columnOf is the first column whose mapping matches.
func (dbsys *SystemFields) columnOf(matches func(mapped any) bool) (string, bool) {
	for column, mapped := range dbsys.Columns {
		if matches(mapped) {
			return column, true
		}
	}
	return "", false
}

// ─── Searching ───────────────────────────────────────────────────────────────

// searchError is why the database can't compare or sort by column, or nil.
func (dbsys *SystemFields) searchError(column string) error {
	name := column[strings.LastIndex(column, ".")+1:]
	switch dbsys.Columns[name].(type) {
	case indexField, encryptedField:
		return fmt.Errorf("db: %s.%s is encrypted and can't be compared or sorted by the database, use WhereEncrypted with a BlindIndex, or SearchEncrypted with a SearchIndex", dbsys.Table, name)
	}
	return nil
}

// searchValues are the index column of an Encrypted column and what text can be
// stored as there: one value per key, so rows written before a key was rotated
// are found too.
func (dbsys *SystemFields) searchValues(column, text string) (string, []any, error) {
	encrypted, ok := dbsys.Columns[column].(encryptedField)
	if !ok {
		return "", nil, fmt.Errorf("db: WhereEncrypted: %s.%s is not an Encrypted column", dbsys.Table, column)
	}
	index, ok := dbsys.columnOf(func(mapped any) bool {
		field, ok := mapped.(indexField)
		return ok && field.indexedProperty() == encrypted.encryptedProperty()
	})
	if !ok {
		return "", nil, fmt.Errorf("db: WhereEncrypted: %s.%s has no BlindIndex column", dbsys.Table, column)
	}
	if text == "" {
		return "", nil, fmt.Errorf("db: WhereEncrypted: can't search %s.%s for an empty text, it has no index", dbsys.Table, column)
	}
	keys, err := encryptionKeys()
	if err != nil {
		return "", nil, fmt.Errorf("db: WhereEncrypted: %w", err)
	}
	values := make([]any, len(keys))
	for position, key := range keys {
		values[position] = key.blindIndex(dbsys.Table, index, text)
	}
	return index, values, nil
}

// WhereEncrypted matches the rows whose Encrypted column holds exactly value,
// through the column's BlindIndex. Upper and lower case differ, so normalise
// the value the same way before saving and searching.
//
//	user := User{}.DB(ctx).WhereEncrypted("cpr", cpr).First()
//
// A mistake, such as a column without a BlindIndex, makes the query fail: see
// Err.
func (parent *ParentDB[T]) WhereEncrypted(column string, value string) T {
	model := any(*parent.dbChild).(interface {
		searchValues(string, string) (string, []any, error)
	})
	index, values, err := model.searchValues(column, value)
	if err != nil {
		parent.rejectQuery(err)
		return *parent.dbChild
	}
	parent.connection().Driver.WhereIn_(index, values)
	return *parent.dbChild
}

// canSearch is false, and makes the query fail, when column is encrypted.
func (parent *ParentDB[T]) canSearch(column string) bool {
	model, ok := any(*parent.dbChild).(interface{ searchError(string) error })
	if !ok {
		return true
	}
	if err := model.searchError(column); err != nil {
		parent.rejectQuery(err)
		return false
	}
	return true
}

// rejectQuery makes the query fail instead of running without the condition
// that couldn't be added: a Delete without it would delete every row.
func (parent *ParentDB[T]) rejectQuery(err error) {
	if parent.queryError == nil {
		parent.queryError = err
		slog.Error("query rejected", "error", err)
	}
}
