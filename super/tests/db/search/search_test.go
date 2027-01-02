package search

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	. "github.com/nicklasjeppesen/going_internal/super/db"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

var first, second, both = []int64{1}, []int64{2}, []int64{1, 2}

func TestFindsPartsOfTextsBeforeAndAfterPacking(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		post(t, 1, "Vi ses på Fredag")
		post(t, 1, "God\n\n  morgen ÆØÅ 💊")
		post(t, 1, "")
		post(t, 1, "fredagsbar")
		check := func() {
			t.Helper()
			wantFound(t, "fred", first, "fredagsbar", "Vi ses på Fredag")
			wantFound(t, "  PÅ  fre", first, "Vi ses på Fredag")
			wantFound(t, "god morgen æ", first, "God\n\n  morgen ÆØÅ 💊")
			wantFound(t, "💊", first, "God\n\n  morgen ÆØÅ 💊")
			wantFound(t, "lørdag", first)
			wantFound(t, "dag god", first) // not across two texts
			wantFound(t, "%", first)
		}
		check()
		pack(t, 4)
		check()
		pack(t, 0)
		post(t, 1, "Fredag igen")
		wantFound(t, "fredag", first, "Fredag igen", "fredagsbar", "Vi ses på Fredag")
		if stored := number(t, pool, `SELECT count(*) FROM search_blocks WHERE lower(body) LIKE '%fredag%' OR body NOT LIKE 'v1:%'`); stored != 0 {
			t.Error("a block isn't encrypted")
		}
	})
}

func TestEachWordIsSearchedForOnItsOwn(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		post(t, 1, "Bamses billedbog")
		post(t, 1, "En billedbog\nom en BAMSE og en kanin")
		post(t, 1, "Bamses tur")
		post(t, 2, "Bamses billedbog i en anden chat")
		check := func() {
			t.Helper()
			for _, text := range []string{"bamse billedbog", "billedbog bamse", "BOG  bam\n", "bamse bamse billed"} {
				wantFound(t, text, first, "En billedbog\nom en BAMSE og en kanin", "Bamses billedbog")
			}
			wantFound(t, "kanin bamse", first, "En billedbog\nom en BAMSE og en kanin")
			wantFound(t, "bamses billedbog", first, "Bamses billedbog")
			wantFound(t, "tur kanin", first) // not in the same text
			wantFound(t, "bamser billedbog", first)
			wantFound(t, "bamse løve", first)
		}
		check()
		pack(t, 4)
		check()

		// The block still has the old text, but the row decides.
		execute(t, pool, `UPDATE messages SET body = (SELECT other.body FROM messages other WHERE other.id = 3) WHERE id = 1`)
		wantFound(t, "billedbog bamses", first)
		wantFound(t, "bamse billedbog", first, "En billedbog\nom en BAMSE og en kanin")
	})
}

func TestOnlyTheGivenGroupsAreSearched(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		post(t, 1, "secret one")
		moved := post(t, 2, "secret two")
		check := func() {
			t.Helper()
			wantFound(t, "secret", nil)
			wantFound(t, "secret", []int64{3})
			wantFound(t, "secret", first, "secret one")
			wantFound(t, "secret", []int64{2, 2, 1}, "secret two", "secret one")
		}
		check()
		pack(t, 2)
		check()

		// Moved to another group, with and without Going knowing it.
		moved.Chat_id = 1
		if err := moved.Update(); err != nil {
			t.Fatal(err)
		}
		wantFound(t, "two", second)
		wantFound(t, "two", first, "secret two")
		pack(t, 1)
		wantFound(t, "two", first, "secret two")
		execute(t, pool, `UPDATE messages SET chat_id = 3 WHERE id = ?`, moved.Id)
		wantFound(t, "two", first)
	})
}

func TestTheQuerysConditionsAndRelationsCount(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		anna := User{}.DB(t.Context())
		anna.Name = "Anna"
		if _, err := anna.Save(); err != nil {
			t.Fatal(err)
		}
		for number := range 1200 {
			execute(t, pool, `INSERT INTO messages (body, chat_id, user_id, hidden) SELECT body, 1, ?, ? FROM messages WHERE id = ? UNION ALL SELECT NULL, 1, 0, 0 WHERE ? = -1`,
				anna.Id, 1, post(t, 1, fmt.Sprintf("word %d", number)).Id, number)
		}
		pack(t, 2400)
		// Half of them are hidden, and the newest visible one is asked for last.
		query := Message{}.DB(t.Context()).With("User").Where("hidden", 1).Where("id", "<=", 40)
		found := query.OrderBy("id").Limit(1).SearchEncrypted("body", "word", 5, 1)
		if query.Err() != nil || len(found) != 5 || found[0].Id != int64(40) && found[0].PrimaryKey() != any(int64(40)) {
			t.Fatalf("found %d, error = %v", len(found), query.Err())
		}
		for _, message := range found {
			if message.Hidden != 1 || message.User().Item().Name != "Anna" {
				t.Fatalf("hidden = %d, user = %q", message.Hidden, message.User().Item().Name)
			}
		}
		none := Message{}.DB(t.Context()).Where("hidden", 7)
		if found := none.SearchEncrypted("body", "word", 5, 1); none.Err() != nil || found == nil || len(found) != 0 {
			t.Errorf("found %v, error = %v", found, none.Err())
		}
	})
}

func TestTheNewestAreFoundFirstAcrossBlocks(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		for number := range 1300 {
			post(t, int64(number%2+1), fmt.Sprintf("word %d", number))
			if number == 900 {
				pack(t, 901)
			}
		}
		if err := edit(t, 3, "word edited"); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			query := Message{}.DB(t.Context())
			found := query.SearchEncrypted("body", "WORD", 1300, both...)
			if query.Err() != nil || len(found) != 1300 {
				t.Fatalf("found %d, error = %v", len(found), query.Err())
			}
			for position, message := range found {
				if message.PrimaryKey() != any(int64(1300-position)) {
					t.Fatalf("number %d is %v", position, message.PrimaryKey())
				}
			}
			if found := query.SearchEncrypted("body", "word", 3, both...); len(found) != 3 || found[0].Body != "word 1299" {
				t.Fatalf("found %d", len(found))
			}
			if _, err := query.PackSearchIndexes(); err != nil {
				t.Fatal(err)
			}
		}
		if blocks := number(t, pool, `SELECT count(*) FROM search_blocks`); blocks != 4 {
			t.Errorf("%d blocks, want 2 for each of the 650 in a chat", blocks)
		}
	})
}

func edit(t *testing.T, id int64, body string) error {
	message := load(t, id)
	message.Body = body
	return message.Update()
}

// ─── Changing ────────────────────────────────────────────────────────────────

const inBlocks = `SELECT COALESCE(SUM(row_count), 0) FROM search_blocks`

func TestAChangedTextLeavesItsBlock(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		changed := post(t, 1, "before")
		post(t, 1, "before too")
		pack(t, 2)
		changed = load(t, changed.Id)
		changed.User_id = 7
		if err := changed.Update(); err != nil {
			t.Fatal(err)
		}
		if version := number(t, pool, `SELECT version FROM search_blocks`); version != 1 || number(t, pool, inBlocks) != 2 {
			t.Error("the block was written although the text is the same")
		}
		changed.Body = "after"
		if err := changed.Update(); err != nil {
			t.Fatal(err)
		}
		wantFound(t, "before", first, "before too")
		wantFound(t, "after", first, "after")
		if rows := number(t, pool, inBlocks); rows != 1 {
			t.Errorf("%d rows in the block, want 1", rows)
		}
		pack(t, 1)
		wantFound(t, "after", first, "after")

		// A model that wasn't loaded writes every column.
		unread := Message{}.DB(t.Context())
		unread.Id, unread.Chat_id, unread.Body = changed.Id, 1, "unread"
		if err := unread.Update(); err != nil {
			t.Fatal(err)
		}
		wantFound(t, "after", first)
		wantFound(t, "unread", first, "unread")
		if rows := number(t, pool, inBlocks); rows != 1 {
			t.Errorf("%d rows in the block, want 1", rows)
		}
	})
}

func TestADeletedTextLeavesItsBlock(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		for number := range 6 {
			post(t, 1, fmt.Sprintf("text %d", number))
		}
		pack(t, 6)
		if err := load(t, 1).Delete(); err != nil {
			t.Fatal(err)
		}
		if err := (Message{}).DB(t.Context()).WhereIn("id", []any{2, 3}).Delete(); err != nil {
			t.Fatal(err)
		}
		if err := (Message{}).DB(t.Context()).OrderByDesc("id").Limit(1).Delete(); err != nil {
			t.Fatal(err)
		}
		if err := (Message{}).DB(t.Context()).Where("id", 99).Delete(); err != nil {
			t.Fatal(err)
		}
		wantFound(t, "text", first, "text 4", "text 3")
		if rows := number(t, pool, inBlocks); rows != 2 {
			t.Errorf("%d rows in the block, want 2", rows)
		}
		if err := (Message{}).DB(t.Context()).Where("chat_id", 1).Delete(); err != nil {
			t.Fatal(err)
		}
		if blocks := number(t, pool, `SELECT count(*) FROM search_blocks`); blocks != 0 {
			t.Errorf("%d empty blocks", blocks)
		}
	})
}

func TestARollbackBringsTheBlockBack(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		post(t, 1, "one")
		post(t, 1, "two")
		pack(t, 2)
		stop := errors.New("stop")
		err := Transaction(t.Context(), func(ctx context.Context) error {
			one := Message{}.DB(ctx).Where("id", 1).First()
			one.Body = "changed"
			if err := errors.Join(one.Update(), Message{}.DB(ctx).Where("id", 2).First().Delete()); err != nil {
				t.Error(err)
			}
			query := Message{}.DB(ctx)
			if found := query.SearchEncrypted("body", "changed", 5, 1); query.Err() != nil || len(found) != 1 {
				t.Errorf("found %d in the transaction, error = %v", len(found), query.Err())
			}
			return stop
		})
		if !errors.Is(err, stop) {
			t.Fatal(err)
		}
		wantFound(t, "changed", first)
		wantFound(t, "one", first, "one")
		wantFound(t, "two", first, "two")
		if rows := number(t, pool, inBlocks); rows != 2 {
			t.Errorf("%d rows in the block, want 2", rows)
		}
	})
}

// ─── Repairing ───────────────────────────────────────────────────────────────

func TestPackingRepairsWhatWasChangedWithoutTheModel(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		for number := range 4 {
			post(t, 1, fmt.Sprintf("text %d", number))
		}
		pack(t, 4)
		execute(t, pool, `DELETE FROM messages WHERE id = 1`)
		wantFound(t, "text", first, "text 3", "text 2", "text 1")
		pack(t, 0)
		if rows := number(t, pool, inBlocks); rows != 3 {
			t.Errorf("%d rows in the block, want 3", rows)
		}

		execute(t, pool, `DELETE FROM search_blocks`)
		pack(t, 3)
		wantFound(t, "text", first, "text 3", "text 2", "text 1")
	})
}

func TestABlockThatCantBeReadHidesNothing(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		post(t, 1, "one")
		post(t, 1, "two")
		pack(t, 2)
		execute(t, pool, `UPDATE search_blocks SET body = 'v1:00000000:AAAA'`)
		wantFound(t, "one", first, "one")
		if err := edit(t, 1, "changed"); err != nil {
			t.Fatal(err)
		}
		pack(t, 2)
		wantFound(t, "changed", first, "changed")
		wantFound(t, "two", first, "two")
	})
}

func TestABlockCantBeReadAsAnotherGroups(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		post(t, 1, "one")
		post(t, 2, "two")
		pack(t, 2)
		execute(t, pool, `UPDATE search_blocks SET body = (SELECT other.body FROM search_blocks other WHERE other.group_id = 2) WHERE group_id = 1`)
		wantFound(t, "two", first)
		wantFound(t, "one", first, "one")
	})
}

func TestPackingEncryptsWithTheNewestKey(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		post(t, 1, "one")
		pack(t, 1)
		t.Setenv("DB_ENCRYPTION_KEYS", secondKey+","+firstKey)
		wantFound(t, "one", first, "one")
		pack(t, 0)
		if err := load(t, 1).Update(); err != nil { // the row itself, which rotating needs
			t.Fatal(err)
		}
		t.Setenv("DB_ENCRYPTION_KEYS", secondKey)
		if body := number(t, pool, `SELECT count(*) FROM search_blocks WHERE version = 2`); body != 1 {
			t.Error("the block wasn't encrypted again")
		}
		wantFound(t, "one", first, "one")
	})
}

func TestARowThatCantBeDecryptedIsReported(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		post(t, 1, "one")
		post(t, 1, "two")
		execute(t, pool, `UPDATE messages SET body = 'damaged' WHERE id = 1`)
		packed, err := (Message{}).DB(t.Context()).PackSearchIndexes()
		if packed != 1 || err == nil || !strings.Contains(err.Error(), "id 1") {
			t.Errorf("packed %d, error = %v", packed, err)
		}
		query := Message{}.DB(t.Context())
		if found := query.SearchEncrypted("body", "two", 5, 1); len(found) != 1 || query.Err() == nil {
			t.Errorf("found %d, error = %v", len(found), query.Err())
		}
	})
}

// ─── Several indexes, and mistakes ───────────────────────────────────────────

func TestTwoIndexesWithoutAGroup(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		note := Note{}.DB(t.Context())
		note.Title, note.Text = "shopping", "milk"
		if _, err := note.Save(); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			for _, search := range []struct {
				column, text string
				want         int
			}{{"title", "shop", 1}, {"text", "shop", 0}, {"text", "ilk", 1}} {
				query := Note{}.DB(t.Context())
				if found := query.SearchEncrypted(search.column, search.text, 5); query.Err() != nil || len(found) != search.want {
					t.Errorf("%v: found %d, error = %v", search, len(found), query.Err())
				}
			}
			if _, err := (Note{}).DB(t.Context()).PackSearchIndexes(); err != nil {
				t.Fatal(err)
			}
		}
		note = Note{}.DB(t.Context()).First()
		note.Text = "bread"
		if err := note.Update(); err != nil {
			t.Fatal(err)
		}
		if blocks := number(t, pool, `SELECT count(*) FROM search_blocks`); blocks != 1 {
			t.Errorf("%d blocks, want only the title's", blocks)
		}
	})
}

func TestMistakesAreErrors(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		post(t, 1, "one")
		for name, search := range map[string]func(query *Message){
			"no text":        func(query *Message) { query.SearchEncrypted("body", " \n ", 5, 1) },
			"no limit":       func(query *Message) { query.SearchEncrypted("body", "one", 0, 1) },
			"the index":      func(query *Message) { query.SearchEncrypted("body_block", "one", 5, 1) },
			"unknown column": func(query *Message) { query.SearchEncrypted("nope", "one", 5, 1) },
			"bad condition":  func(query *Message) { query.Where("body", "one").SearchEncrypted("body", "one", 5, 1) },
		} {
			query := Message{}.DB(t.Context())
			if search(query); query.Err() == nil {
				t.Errorf("%s: no error", name)
			}
		}
		note := Note{}.DB(t.Context())
		if note.SearchEncrypted("title", "a", 5, 1); note.Err() == nil {
			t.Error("a group for an index without one: no error")
		}
		if _, err := (User{}).DB(t.Context()).PackSearchIndexes(); err == nil {
			t.Error("packing a model without an index: no error")
		}

		for name, columns := range map[string]func(message *Message) Columns{
			"not encrypted": func(message *Message) Columns {
				return Columns{"body": &message.Body, "body_block": SearchIndex(&message.Body)}
			},
			"group not mapped": func(message *Message) Columns {
				return Columns{"body": Encrypted(&message.Body), "body_block": SearchIndex(&message.Body, &message.Chat_id)}
			},
			"two groups": func(message *Message) Columns {
				return Columns{"body": Encrypted(&message.Body), "chat_id": &message.Chat_id, "user_id": &message.User_id,
					"body_block": SearchIndex(&message.Body, &message.Chat_id, &message.User_id)}
			},
		} {
			message := Message{}.DB(t.Context())
			message.Columns = columns(message)
			if _, err := message.Save(); err == nil {
				t.Errorf("%s: no error", name)
			}
		}
	})
}
