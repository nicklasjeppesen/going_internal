package db

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"

	. "github.com/nicklasjeppesen/going_internal/super/collections"
	types "github.com/nicklasjeppesen/going_internal/super/db/types"
)

const (
	blocksAtATime = 8   // how many blocks a search has in memory
	looseAtATime  = 500 // and how many rows that aren't in one
	maxConfirm    = 1000
	searchTries   = 3
)

// SearchEncrypted returns the rows with every word of text somewhere in the
// Encrypted column, newest (highest id) first and at most limit of them. A word
// may be a part of a longer one, and their order doesn't matter: "book bear" finds
// "The bears' book". Upper and lower case are the same. The column needs a
// SearchIndex.
//
// Only rows in groups are found: the chats the user is in, never all of them.
// Without a group nothing is found. An index without a group takes none.
//
//	query := Message{}.DB(ctx).With("User").Where("deleted_at", 0)
//	messages := query.SearchEncrypted("body", "fred", 50, chatIds...)
//	if err := query.Err(); err != nil {
//
// The query's conditions and With count as in Get, but not its ordering, Limit
// and OffSet. Err tells why a search failed, also when a part of the texts
// couldn't be read.
func (parent *ParentDB[T]) SearchEncrypted(column, text string, limit int, groups ...int64) Collection[T] {
	parent.readError = parent.queryError
	if parent.readError != nil {
		return Collection[T]{}
	}
	index, err := parent.searchIndexOf(column)
	words := searchedWords(text)
	switch {
	case err != nil:
	case len(words) == 0:
		err = fmt.Errorf("db: SearchEncrypted: can't search %s.%s for an empty text", index.table, column)
	case limit < 1:
		err = fmt.Errorf("db: SearchEncrypted: the limit must be at least 1, not %d", limit)
	case index.group == "" && len(groups) > 0:
		err = fmt.Errorf("db: SearchEncrypted: the SearchIndex of %s.%s has no group", index.table, column)
	}
	if err != nil {
		slog.ErrorContext(parent.ctx, "search rejected", "error", err)
		parent.readError = err
		return Collection[T]{}
	}
	if index.group == "" {
		groups = []int64{0}
	}
	if len(groups) == 0 {
		return Collection[T]{}
	}

	// A row that is moved in or out of a block while the search runs can be missed
	// in both places. Then a block was written, and the search starts over.
	blocks, err := parent.blocksOf(index, groups)
	for try := 1; err == nil; try++ {
		search := blockSearch[T]{parent: parent, index: index, groups: groups, words: words, limit: limit, blocks: blocks}
		if err = search.run(); err != nil {
			break
		}
		var after []blockPlace
		if after, err = parent.blocksOf(index, groups); err != nil {
			break
		}
		if try == searchTries || slices.Equal(blocks, after) {
			parent.readError = errors.Join(search.failures...)
			return search.found
		}
		blocks = after
	}
	parent.readError = fmt.Errorf("db: SearchEncrypted: %w", err)
	return Collection[T]{}
}

func (parent *ParentDB[T]) searchIndexOf(column string) (searchIndex, error) {
	indexes, err := parent.searchIndexes((*parent.dbChild).GetKeys()...)
	if err != nil {
		return searchIndex{}, fmt.Errorf("db: SearchEncrypted: %w", err)
	}
	for _, index := range indexes {
		if index.text == column {
			return index, nil
		}
	}
	return searchIndex{}, fmt.Errorf("db: SearchEncrypted: %s.%s has no SearchIndex", (*parent.dbChild).GetTable(), column)
}

// searchedWords are the different words of a search, as searchable writes them.
// The longest are first: the fewest texts have those, so the rest of a search
// rarely has to look for more than one.
func searchedWords(text string) []string {
	words := strings.Fields(searchable(text))
	slices.SortFunc(words, func(first, second string) int {
		return cmp.Or(cmp.Compare(len(second), len(first)), strings.Compare(first, second))
	})
	return slices.Compact(words)
}

// hasEvery reports whether each word is somewhere in text.
func hasEvery(words []string, text string) bool {
	return !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) })
}

// blockPlace is a block without its texts.
type blockPlace struct{ id, lastRow, group, version int64 }

// blocksOf are the groups' blocks, the one with the newest row first.
func (parent *ParentDB[T]) blocksOf(index searchIndex, groups []int64) ([]blockPlace, error) {
	query := parent.blocks(index).WhereIn_("group_id", anyOf(groups))
	found := query.Get_(parent.DbConn(), []string{"id", "last_id", "group_id", "version"})
	if err := query.ReadError_(); err != nil {
		return nil, err
	}
	places := make([]blockPlace, len(found))
	for position, values := range found {
		place := &places[position]
		if err := errors.Join(assign(&place.id, cell(values[0])), assign(&place.lastRow, cell(values[1])),
			assign(&place.group, cell(values[2])), assign(&place.version, cell(values[3]))); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(places, func(a, b blockPlace) int {
		return cmp.Or(cmp.Compare(b.lastRow, a.lastRow), cmp.Compare(b.id, a.id))
	})
	return places, nil
}

// blockSearch is one run through the texts, newest first. It stops as soon as
// nothing unread can be newer than what it has.
type blockSearch[T types.IDB[T]] struct {
	parent *ParentDB[T]
	index  searchIndex
	groups []int64
	words  []string // every one of them must be in the text
	limit  int

	blocks   []blockPlace     // not read yet
	read     map[int64]string // the next ones, as they are stored
	looseEnd bool             // every loose row has been read
	loose    int64            // the rows with a lower id haven't

	matches  []int64        // rows with the words, not confirmed
	seen     map[int64]bool // every row that has been in matches
	found    Collection[T]
	failures []error
}

func (search *blockSearch[T]) run() error {
	search.loose, search.seen, search.found = math.MaxInt64, map[int64]bool{}, Collection[T]{}
	for confirm := search.limit; len(search.found) < search.limit; {
		unread := search.newestUnread()
		ready := 0
		for _, row := range search.matches {
			if row > unread {
				ready++
			}
		}
		if ready > 0 && (ready+len(search.found) >= search.limit || ready >= maxConfirm || unread == 0) {
			slices.SortFunc(search.matches, func(a, b int64) int { return cmp.Compare(b, a) })
			next := min(ready, max(confirm-len(search.found), 1), maxConfirm)
			rows := search.matches[:next]
			search.matches = search.matches[next:]
			if err := search.confirm(rows); err != nil {
				return err
			}
			confirm *= 2 // the query's conditions leave many out
			continue
		}
		if unread == 0 {
			return nil
		}
		var err error
		if !search.looseEnd && search.loose-1 >= unread {
			err = search.readLoose()
		} else {
			err = search.readBlock()
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// newestUnread is the highest id that may not have been read yet, 0 when all
// have.
func (search *blockSearch[T]) newestUnread() int64 {
	newest := int64(0)
	if !search.looseEnd {
		newest = search.loose - 1
	}
	if len(search.blocks) > 0 {
		newest = max(newest, search.blocks[0].lastRow)
	}
	return newest
}

func (search *blockSearch[T]) match(text searchText) {
	if hasEvery(search.words, text.text) && !search.seen[text.row] {
		search.seen[text.row] = true
		search.matches = append(search.matches, text.row)
	}
}

func (search *blockSearch[T]) readLoose() error {
	query := search.parent.looseRows(search.index, search.groups).Where_("id", []any{"<", search.loose})
	query.OrderByDesc_("id")
	query.Limit_(looseAtATime)
	last, count, err := search.readRows(query)
	search.loose, search.looseEnd = last, count < looseAtATime
	return err
}

func (search *blockSearch[T]) readBlock() error {
	block := search.blocks[0]
	if _, ok := search.read[block.id]; !ok {
		if err := search.fetch(search.blocks[:min(blocksAtATime, len(search.blocks))]); err != nil {
			return err
		}
	}
	search.blocks = search.blocks[1:]
	stored, ok := search.read[block.id]
	if !ok {
		return nil // deleted meanwhile, so the search starts over
	}
	delete(search.read, block.id)
	encoded, err := decrypt(blocksTable, blockContext(search.index, block.group), stored)
	if err == nil {
		err = decodeTexts(encoded, search.match)
	}
	if err != nil {
		slog.WarnContext(search.parent.ctx, "a search block can't be read, so its rows are read one by one", "index", search.index.source(), "block", block.id, "error", err)
		return search.readRowsOf(block.id)
	}
	return nil
}

// readRowsOf reads the rows of a block without using it.
func (search *blockSearch[T]) readRowsOf(block int64) error {
	_, _, err := search.readRows(search.parent.writeDriver().Where_(search.index.column, []any{block}))
	return err
}

// readRows looks for the words in the rows that query finds. last is the last of
// them, and count how many there were.
func (search *blockSearch[T]) readRows(query types.IDrivers) (last int64, count int, err error) {
	rows := query.Get_(search.parent.DbConn(), []string{"id", search.index.text})
	if err := query.ReadError_(); err != nil {
		return 0, 0, err
	}
	for _, values := range rows {
		text, err := readText(search.index, values)
		if text.row == 0 {
			return 0, 0, err
		}
		last = text.row
		if err != nil {
			search.failures = append(search.failures, err)
			continue
		}
		search.match(text)
	}
	return last, len(rows), nil
}

// fetch reads blocks from the database.
func (search *blockSearch[T]) fetch(blocks []blockPlace) error {
	ids := make([]any, len(blocks))
	for position, block := range blocks {
		ids[position] = block.id
	}
	query := search.parent.blocks(search.index).WhereIn_("id", ids)
	rows := query.Get_(search.parent.DbConn(), []string{"id", "body"})
	if err := query.ReadError_(); err != nil {
		return err
	}
	search.read = make(map[int64]string, len(rows))
	for _, values := range rows {
		var id int64
		var stored string
		if err := errors.Join(assign(&id, cell(values[0])), assign(&stored, cell(values[1]))); err != nil {
			return err
		}
		search.read[id] = stored
	}
	return nil
}

// confirm gets the rows with the query's own conditions. They must still be in
// one of the groups and have the words: the blocks never decide who sees a row.
func (search *blockSearch[T]) confirm(ids []int64) error {
	parent := search.parent
	query := parent.queryDriver()
	defer func() { parent.creator.Driver = query }()
	narrowed := query.CloneQuery_().WhereIn_("id", anyOf(ids))
	if search.index.group != "" {
		narrowed.WhereIn_(search.index.group, anyOf(search.groups))
	}
	parent.creator.Driver = narrowed

	rows := parent.Get()
	if err := narrowed.ReadError_(); err != nil {
		return err
	}
	if parent.readError != nil {
		search.failures = append(search.failures, parent.readError)
	}
	byID := make(map[int64]T, len(rows))
	for _, row := range rows {
		var id int64
		if err := assign(&id, row.PrimaryKey()); err != nil {
			return err
		}
		byID[id] = row
	}
	for _, id := range ids {
		row, ok := byID[id]
		if !ok || len(search.found) == search.limit {
			continue
		}
		if model, ok := any(row).(searchedModel); ok && hasEvery(search.words, searchable(model.plainText(search.index.text))) {
			search.found = append(search.found, row)
		}
	}
	return nil
}
