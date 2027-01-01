package db

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"

	types "github.com/nicklasjeppesen/going_internal/super/db/types"
)

// A block is full with blockRows rows or blockBytes of text. Larger ones are
// faster to search, but all of a block is written again when one of its texts is
// changed.
const (
	blockRows  = 500
	blockBytes = 64 << 10
)

const blocksTable = "search_blocks"

// searchBlock is a row in search_blocks.
type searchBlock struct {
	id      int64 // 0 when it isn't stored yet
	group   int64
	version int64
	texts   []searchText
}

// searchText is the text of one row, as it is searched.
type searchText struct {
	row  int64
	text string
}

// searchable is text as it is searched: without regard to upper and lower case,
// and with one space where there are several or a new line.
func searchable(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

func (block *searchBlock) isFull() bool {
	size := 0
	for _, text := range block.texts {
		size += len(text.text)
	}
	return len(block.texts) >= blockRows || size >= blockBytes
}

// encode writes each text as its row, its length and the text.
func (block *searchBlock) encode() string {
	var encoded []byte
	for _, text := range block.texts {
		encoded = binary.AppendUvarint(encoded, uint64(text.row))
		encoded = binary.AppendUvarint(encoded, uint64(len(text.text)))
		encoded = append(encoded, text.text...)
	}
	return string(encoded)
}

var errDamagedBlock = errors.New("the search block is damaged")

// decodeTexts calls found with each text of an encoded block.
func decodeTexts(encoded string, found func(searchText)) error {
	number := func() (uint64, bool) {
		value, length := binary.Uvarint([]byte(encoded[:min(len(encoded), binary.MaxVarintLen64)]))
		if length <= 0 {
			return 0, false
		}
		encoded = encoded[length:]
		return value, true
	}
	for len(encoded) > 0 {
		row, ok := number()
		if !ok {
			return errDamagedBlock
		}
		length, ok := number()
		if !ok || length > uint64(len(encoded)) {
			return errDamagedBlock
		}
		found(searchText{int64(row), encoded[:length]})
		encoded = encoded[length:]
	}
	return nil
}

// blockContext is what an encrypted block is bound to, so it can't be read as
// another group's.
func blockContext(index searchIndex, group int64) string {
	return index.source() + "\x00" + strconv.FormatInt(group, 10)
}

// blocks is a query for the index's blocks.
func (parent *ParentDB[T]) blocks(index searchIndex) types.IDrivers {
	query := parent.connection().Driver.Clone()
	query.SetTable(blocksTable)
	return query.Where_("source", []any{index.source()})
}

// lockBlock reads the first block that query finds, for changing it. It is nil
// when there is none. With unreadable the block is there, but can't be decrypted.
func (parent *ParentDB[T]) lockBlock(conn types.DBTX, index searchIndex, query types.IDrivers) (block *searchBlock, unreadable, err error) {
	values := lockRows(query).First_(conn, []string{"id", "group_id", "version", "body"})
	if err := query.ReadError_(); err != nil || values == nil {
		return nil, nil, err
	}
	block = &searchBlock{}
	var stored string
	if err := errors.Join(assign(&block.id, cell(values[0])), assign(&block.group, cell(values[1])),
		assign(&block.version, cell(values[2])), assign(&stored, cell(values[3]))); err != nil {
		return nil, nil, err
	}
	encoded, unreadable := decrypt(blocksTable, blockContext(index, block.group), stored)
	if unreadable == nil {
		unreadable = decodeTexts(encoded, func(text searchText) { block.texts = append(block.texts, text) })
	}
	return block, unreadable, nil
}

// writeBlock stores the block, or deletes it when there is nothing left in it.
func (parent *ParentDB[T]) writeBlock(conn types.DBTX, index searchIndex, block *searchBlock) error {
	if len(block.texts) == 0 {
		if block.id == 0 {
			return nil
		}
		return parent.blocks(index).Delete_(conn, block.id)
	}
	stored, err := encrypt(blocksTable, blockContext(index, block.group), block.encode())
	if err != nil {
		return err
	}
	last := slices.MaxFunc(block.texts, func(a, b searchText) int { return cmp.Compare(a.row, b.row) }).row
	block.version++
	columns := []string{"source", "group_id", "last_id", "row_count", "version", "key_id", "body"}
	values := []any{index.source(), block.group, last, int64(len(block.texts)), block.version, keyOf(stored), stored}
	if block.id != 0 {
		return parent.blocks(index).Where_("id", []any{block.id}).Update_(conn, columns, values)
	}
	made, err := parent.blocks(index).Save_(conn, columns, values, []string{"id"})
	if err != nil {
		return err
	}
	return assign(&block.id, made[0])
}

// keyOf is the id of the key a value is encrypted with.
func keyOf(stored string) string {
	return strings.Split(stored, ":")[1]
}

// setBlock writes which block the rows that query finds are in, nil for none.
func (parent *ParentDB[T]) setBlock(conn types.DBTX, index searchIndex, query types.IDrivers, block any) error {
	return ignoreNoRows(query.Update_(conn, []string{index.column}, []any{block}))
}

// removeFromBlock takes the texts of rows out of a block.
func (parent *ParentDB[T]) removeFromBlock(conn types.DBTX, index searchIndex, id int64, rows []int64) error {
	block, unreadable, err := parent.lockBlock(conn, index, parent.blocks(index).Where_("id", []any{id}))
	if err != nil || block == nil {
		return err
	}
	if unreadable != nil {
		return parent.dropBlock(conn, index, block.id, unreadable)
	}
	block.texts = slices.DeleteFunc(block.texts, func(text searchText) bool { return slices.Contains(rows, text.row) })
	return parent.writeBlock(conn, index, block)
}

// dropBlock deletes a block that can't be read. Its rows are put in a new one
// the next time.
func (parent *ParentDB[T]) dropBlock(conn types.DBTX, index searchIndex, id int64, reason error) error {
	slog.WarnContext(parent.ctx, "a search block can't be read and is made again", "index", index.source(), "block", id, "error", reason)
	if err := parent.setBlock(conn, index, parent.writeDriver().Where_(index.column, []any{id}), nil); err != nil {
		return err
	}
	return parent.blocks(index).Delete_(conn, id)
}

// ─── Packing ─────────────────────────────────────────────────────────────────

// PackSearchIndexes puts the rows that aren't in a block yet into one, for every
// SearchIndex the model has, and returns how many it was. Call it from a job,
// such as every five minutes; the first time it takes all the rows there are.
//
//	_, err := Message{}.DB(job.Ctx()).PackSearchIndexes()
//
// It works in small transactions, so others can write in between, and may be
// stopped at any time. Several instances of the app can run it at once.
//
// It also repairs the blocks: texts of rows that were deleted outside the model
// (ON DELETE CASCADE, raw SQL) are removed, and blocks that were encrypted with
// an older key are encrypted with the first one of DB_ENCRYPTION_KEYS.
//
// To make all blocks again, delete them: DELETE FROM search_blocks.
//
// A row that can't be decrypted is left out, and is in the error with the
// others packed.
func (parent *ParentDB[T]) PackSearchIndexes() (int, error) {
	child := *parent.dbChild
	indexes, err := parent.searchIndexes(child.GetKeys()...)
	if err != nil {
		return 0, err
	}
	if len(indexes) == 0 {
		return 0, fmt.Errorf("db: PackSearchIndexes: %T has no SearchIndex column", child)
	}
	total := 0
	var failures []error
	for _, index := range indexes {
		if err := parent.repairBlocks(index); err != nil {
			return total, fmt.Errorf("search index %s: %w", index.source(), err)
		}
		groups, err := parent.looseGroups(index)
		if err != nil {
			return total, fmt.Errorf("search index %s: %w", index.source(), err)
		}
		for _, group := range groups {
			for after, more := int64(0), true; more; {
				packed := packing{after: after}
				if err := parent.atomically(func(conn types.DBTX) error { return parent.packNext(conn, index, group, &packed) }); err != nil {
					return total, fmt.Errorf("search index %s: %w", index.source(), err)
				}
				total += packed.rows
				failures = append(failures, packed.failures...)
				after, more = packed.after, packed.more
			}
		}
	}
	return total, errors.Join(failures...)
}

// looseGroups are the groups with rows that aren't in a block.
func (parent *ParentDB[T]) looseGroups(index searchIndex) ([]int64, error) {
	loose := parent.writeDriver().WhereNull_(index.column)
	if index.group == "" {
		return []int64{0}, nil
	}
	counts, err := loose.CountBy_(parent.DbConn(), index.group)
	if err != nil {
		return nil, err
	}
	var groups []int64
	for value := range maps.Keys(counts) {
		if value == nil {
			continue // a row without a group can't be searched
		}
		var group int64
		if err := assign(&group, value); err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	slices.Sort(groups)
	return groups, nil
}

// packing is how far PackSearchIndexes is in a group.
type packing struct {
	after    int64 // the last row it has looked at
	more     bool
	rows     int
	failures []error
}

// packNext fills the group's newest block, or a new one when that is full.
func (parent *ParentDB[T]) packNext(conn types.DBTX, index searchIndex, group int64, packed *packing) error {
	query := parent.looseRows(index, []int64{group}).Where_("id", []any{">", packed.after})
	query.OrderBy_("id")
	query.Limit_(blockRows)
	loose := lockRows(query).Get_(conn, []string{"id", index.text})
	if err := query.ReadError_(); err != nil {
		return err
	}
	if len(loose) == 0 {
		return nil
	}

	newest := parent.blocks(index).Where_("group_id", []any{group})
	newest.OrderByDesc_("id")
	block, unreadable, err := parent.lockBlock(conn, index, newest)
	if err != nil {
		return err
	}
	if block == nil || unreadable != nil || block.isFull() {
		block = &searchBlock{group: group}
	}

	var rows []any
	packed.more = len(loose) == blockRows
	for _, values := range loose {
		if block.isFull() {
			packed.more = true
			break
		}
		text, err := readText(index, values)
		if text.row == 0 {
			return err
		}
		packed.after = text.row
		if err != nil {
			packed.failures = append(packed.failures, err)
			continue
		}
		block.texts = append(block.texts, text)
		rows = append(rows, text.row)
	}
	if len(rows) == 0 {
		return nil
	}
	if err := parent.writeBlock(conn, index, block); err != nil {
		return err
	}
	packed.rows = len(rows)
	return parent.setBlock(conn, index, parent.writeDriver().WhereIn_("id", rows), block.id)
}

// looseRows is a query for the rows that aren't in a block.
func (parent *ParentDB[T]) looseRows(index searchIndex, groups []int64) types.IDrivers {
	query := parent.writeDriver().WhereNull_(index.column)
	if index.group == "" {
		return query
	}
	return query.WhereIn_(index.group, anyOf(groups))
}

// readText is the text in a row's id and Encrypted column. Its row is 0 when not
// even that could be read.
func readText(index searchIndex, values []any) (searchText, error) {
	var row int64
	if err := assign(&row, cell(values[0])); err != nil {
		return searchText{}, fmt.Errorf("a SearchIndex needs ids that are whole numbers: %w", err)
	}
	if cell(values[1]) == nil {
		return searchText{row: row}, nil
	}
	var stored string
	err := assign(&stored, cell(values[1]))
	if err == nil {
		stored, err = decrypt(index.table, index.text, stored)
	}
	if err != nil {
		return searchText{row: row}, fmt.Errorf("%s with id %d: column %s: %w", index.table, row, index.text, err)
	}
	return searchText{row, searchable(stored)}, nil
}

func anyOf(numbers []int64) []any {
	values := make([]any, len(numbers))
	for position, number := range numbers {
		values[position] = number
	}
	return values
}

// ─── Repairing ───────────────────────────────────────────────────────────────

// repairBlocks finds what was changed without the model. Each of its queries is
// answered from the indexes, and normally finds nothing.
func (parent *ParentDB[T]) repairBlocks(index searchIndex) error {
	keys, err := encryptionKeys()
	if err != nil {
		return err
	}

	// The column names come from the model's Columns, never from a request.
	homeless := fmt.Sprintf(`FROM %[1]s WHERE %[2]s IS NOT NULL AND %[2]s NOT IN (SELECT id FROM %[3]s WHERE source = ?)`,
		index.table, index.column, blocksTable)
	if rows, err := parent.Select("SELECT id "+homeless+" LIMIT 1", index.source()); err != nil {
		return err
	} else if len(rows) > 0 {
		free := fmt.Sprintf("UPDATE %s SET %s = NULL WHERE id IN (SELECT id %s)", index.table, index.column, homeless)
		if err := parent.atomically(func(conn types.DBTX) error {
			_, err := conn.ExecContext(parent.ctx, parent.connection().Driver.Rebind_(free), index.source())
			return err
		}); err != nil {
			return err
		}
	}

	wrong, err := parent.Select(fmt.Sprintf(`SELECT blocks.id AS id FROM %[3]s blocks
		LEFT JOIN (SELECT %[2]s AS block, COUNT(*) AS members FROM %[1]s WHERE %[2]s IS NOT NULL GROUP BY %[2]s) counted ON counted.block = blocks.id
		WHERE blocks.source = ? AND (blocks.key_id <> ? OR blocks.row_count <> COALESCE(counted.members, 0))`,
		index.table, index.column, blocksTable), index.source(), keys[0].id)
	if err != nil {
		return err
	}
	for _, row := range wrong {
		var id int64
		if err := assign(&id, row["id"]); err != nil {
			return err
		}
		if err := parent.atomically(func(conn types.DBTX) error { return parent.repairBlock(conn, index, id) }); err != nil {
			return err
		}
	}
	return nil
}

// repairBlock writes a block again with the texts of the rows that are in it.
func (parent *ParentDB[T]) repairBlock(conn types.DBTX, index searchIndex, id int64) error {
	block, unreadable, err := parent.lockBlock(conn, index, parent.blocks(index).Where_("id", []any{id}))
	if err != nil || block == nil {
		return err
	}
	if unreadable != nil {
		return parent.dropBlock(conn, index, id, unreadable)
	}
	members := parent.writeDriver().Where_(index.column, []any{id})
	found := members.Get_(conn, []string{"id"})
	if err := members.ReadError_(); err != nil {
		return err
	}
	inBlock := map[int64]bool{}
	for _, values := range found {
		var row int64
		if err := assign(&row, cell(values[0])); err != nil {
			return err
		}
		inBlock[row] = true
	}
	block.texts = slices.DeleteFunc(block.texts, func(text searchText) bool {
		keep := inBlock[text.row]
		delete(inBlock, text.row)
		return !keep
	})
	if len(inBlock) > 0 { // rows whose text isn't there
		lost := slices.Collect(maps.Keys(inBlock))
		if err := parent.setBlock(conn, index, parent.writeDriver().WhereIn_("id", anyOf(lost)), nil); err != nil {
			return err
		}
	}
	return parent.writeBlock(conn, index, block)
}
