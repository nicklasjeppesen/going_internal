package db

import (
	"cmp"
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"slices"

	drivers "github.com/nicklasjeppesen/going_internal/super/db/drivers"
	types "github.com/nicklasjeppesen/going_internal/super/db/types"
)

// Searching in encrypted texts.
//
// The database can't look inside an Encrypted column, so finding the rows with a
// word in it means decrypting them all. That is slow with one row at a time. A
// SearchIndex keeps the texts of up to 500 rows together in one encrypted block,
// and a search reads the blocks a few at a time:
//
//	"chat_id":    &message.ChatId,
//	"body":       Encrypted(&message.Body),
//	"body_block": SearchIndex(&message.Body, &message.ChatId),
//
//	found := Message{}.DB(ctx).With("User").SearchEncrypted("body", "fred", 50, chatIds...)
//
// The blocks are in the table search_blocks (see SearchSchema), and body_block
// is the one the row is in. It is NULL for a row that isn't in one yet. Those
// are decrypted one by one, so a new row is found right away; a job that calls
// PackSearchIndexes puts them in blocks.
//
// Save, Update and Delete take care of the rest. A text that is changed or
// deleted is taken out of its block in the same transaction, so nothing of it is
// left there. The blocks are only a copy: without them everything is still
// found, only slower.

// searchIndexField is a SearchIndex cast of any type.
type searchIndexField interface {
	Cast
	searchedProperty() any     // the pointer to the property
	groupProperties() []*int64 // the pointer to the group, if there is one
}

type searchIndexCast[T ~string] struct {
	field  *T
	groups []*int64
}

// SearchIndex makes the property that an Encrypted column also maps possible to
// search with SearchEncrypted, which finds parts of words too. Its column is the
// row's block in search_blocks: a whole number that is NULL from the start.
//
// Rows with the same group, such as the messages of a chat, are kept together,
// and a search only reads the groups it is given. Always have one when not
// everybody may see every row. It must be mapped to a column of its own.
//
// Whoever reads the database can see how many rows a group has and how long
// their texts are in all, which the encrypted column also shows, but nothing of
// what they say.
func SearchIndex[T ~string](field *T, group ...*int64) Cast {
	return searchIndexCast[T]{field, group}
}

func (cast searchIndexCast[T]) searchedProperty() any     { return cast.field }
func (cast searchIndexCast[T]) groupProperties() []*int64 { return cast.groups }

func (cast searchIndexCast[T]) ToDatabase() (any, error) { return nil, nil }
func (cast searchIndexCast[T]) FromDatabase(any) error   { return nil }

//go:embed search_schema/sqlite.sql
var sqliteSearchSchema string

//go:embed search_schema/postgres.sql
var postgresSearchSchema string

// SearchSchema is the table search_blocks for driver, named as in DB_CONNECTION
// ("sqlite" or "Postgres"). Copy it into a migration.
func SearchSchema(driver string) (string, error) {
	switch driver {
	case "sqlite":
		return sqliteSearchSchema, nil
	case "Postgres":
		return postgresSearchSchema, nil
	}
	return "", fmt.Errorf("db: no search schema for the driver %q", driver)
}

// ─── The columns of an index ─────────────────────────────────────────────────

// searchIndex is the names of a SearchIndex's columns.
type searchIndex struct {
	table  string
	column string // the block the row is in
	text   string // the Encrypted column
	group  string // "" when the index has no group
}

// source is the index's name in search_blocks.
func (index searchIndex) source() string { return index.table + "." + index.column }

func (dbsys *SystemFields) searchIndex(column string) (searchIndex, error) {
	index := searchIndex{table: dbsys.Table, column: column}
	field, ok := dbsys.Columns[column].(searchIndexField)
	if !ok {
		return index, fmt.Errorf("db: %s.%s is not a SearchIndex", dbsys.Table, column)
	}
	index.text, ok = dbsys.columnOf(func(mapped any) bool {
		encrypted, ok := mapped.(encryptedField)
		return ok && encrypted.encryptedProperty() == field.searchedProperty()
	})
	if !ok {
		return index, errors.New("SearchIndex needs an Encrypted column for the same property")
	}
	switch groups := field.groupProperties(); len(groups) {
	case 0:
	case 1:
		index.group, ok = dbsys.columnOf(func(mapped any) bool { return mapped == any(groups[0]) })
		if !ok {
			return index, errors.New("SearchIndex needs its group to be mapped to a column too")
		}
	default:
		return index, errors.New("SearchIndex takes one group")
	}
	return index, nil
}

// searchIndexesAmong are the SearchIndexes among columns.
func (dbsys *SystemFields) searchIndexesAmong(columns []string) ([]searchIndex, error) {
	var indexes []searchIndex
	for _, column := range columns {
		if _, ok := dbsys.Columns[column].(searchIndexField); !ok {
			continue
		}
		index, err := dbsys.searchIndex(column)
		if err != nil {
			return nil, fmt.Errorf("column %s: %w", column, err)
		}
		indexes = append(indexes, index)
	}
	slices.SortFunc(indexes, func(a, b searchIndex) int { return cmp.Compare(a.column, b.column) })
	return indexes, nil
}

// isSearchedChanged is true when the row may no longer belong in its block: the
// text or the group isn't known to be what the row holds.
func (dbsys *SystemFields) isSearchedChanged(index searchIndex) bool {
	for _, column := range []string{index.text, index.group} {
		if column == "" {
			continue
		}
		if _, unchanged := dbsys.unchangedColumn(column); !unchanged {
			return true
		}
	}
	return false
}

// plainText is the text an Encrypted column's property holds.
func (dbsys *SystemFields) plainText(column string) string {
	field, ok := dbsys.Columns[column].(interface{ currentValue() any })
	if !ok {
		return ""
	}
	text, _ := field.currentValue().(string)
	return text
}

// searchedModel is a model that embeds ActiveRecord.
type searchedModel interface {
	searchIndexesAmong(columns []string) ([]searchIndex, error)
	plainText(column string) string
}

func (parent *ParentDB[T]) searchIndexes(columns ...string) ([]searchIndex, error) {
	model, ok := any(*parent.dbChild).(searchedModel)
	if !ok {
		return nil, nil
	}
	return model.searchIndexesAmong(columns)
}

// ─── Writing ─────────────────────────────────────────────────────────────────

// atomically runs fn in a transaction: the one the model is in, or else a new
// one that the model is in while fn runs.
func (parent *ParentDB[T]) atomically(fn func(conn types.DBTX) error) error {
	before := parent.dbconn
	conn := parent.DbConn()
	pool, ok := conn.(*sql.DB)
	if !ok {
		return fn(conn)
	}
	return transactionOn(parent.ctx, pool, func(ctx context.Context) error {
		tx := TxFrom(ctx)
		parent.dbconn = tx
		defer func() { parent.dbconn = before }()
		return fn(tx)
	})
}

// lockRows makes the rows a query reads wait for who else changes them. SQLite
// has one writer at a time, and needs no lock.
func lockRows(query types.IDrivers) types.IDrivers {
	if _, ok := query.(*drivers.PostgresDB); ok {
		query.LockForUpdate_()
	}
	return query
}

// leaveBlocks takes the rows that the query finds out of their blocks, and
// returns their ids. The rows still say which block they were in.
func (parent *ParentDB[T]) leaveBlocks(conn types.DBTX, indexes []searchIndex, query types.IDrivers) ([]any, error) {
	columns := []string{"id"}
	for _, index := range indexes {
		columns = append(columns, index.column)
	}
	found := lockRows(query).Get_(conn, columns)
	if err := query.ReadError_(); err != nil {
		return nil, err
	}
	ids := make([]any, len(found))
	leaving := make([]map[int64][]int64, len(indexes)) // of each index: the rows by their block
	for position, values := range found {
		ids[position] = cell(values[0])
		for number := range indexes {
			if cell(values[number+1]) == nil {
				continue
			}
			var row, block int64
			if err := errors.Join(assign(&row, cell(values[0])), assign(&block, cell(values[number+1]))); err != nil {
				return nil, err
			}
			if leaving[number] == nil {
				leaving[number] = map[int64][]int64{}
			}
			leaving[number][block] = append(leaving[number][block], row)
		}
	}
	for number, index := range indexes {
		blocks := make([]int64, 0, len(leaving[number]))
		for block := range leaving[number] {
			blocks = append(blocks, block)
		}
		slices.Sort(blocks) // the same order for everyone, so two don't wait for each other
		for _, block := range blocks {
			if err := parent.removeFromBlock(conn, index, block, leaving[number][block]); err != nil {
				return nil, fmt.Errorf("search index %s: %w", index.source(), err)
			}
		}
	}
	return ids, nil
}

// deleteSearched deletes the rows the query finds, and their texts in blocks.
func (parent *ParentDB[T]) deleteSearched(indexes []searchIndex, query types.IDrivers) error {
	return parent.atomically(func(conn types.DBTX) error {
		ids, err := parent.leaveBlocks(conn, indexes, query)
		if err != nil {
			return fmt.Errorf("delete from %s: %w", (*parent.dbChild).GetTable(), err)
		}
		if len(ids) == 0 {
			return nil
		}
		return parent.writeDriver().WhereIn_("id", ids).Delete_(conn, nil)
	})
}

// cell is a value as Get_ gives it: a pointer to an any.
func cell(value any) any {
	if pointer, ok := value.(*any); ok {
		return *pointer
	}
	return value
}
