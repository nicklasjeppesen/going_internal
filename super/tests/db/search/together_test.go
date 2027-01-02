package search

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"

	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

// Many random changes must give the same as looking through every row.
func TestSearchingIsLikeReadingEveryRow(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		random := rand.New(rand.NewPCG(1, 2))
		words := []string{"fredag", "Fred", "møde", "kaffe", "kaf", "dag"}
		sentence := func() string {
			return words[random.IntN(len(words))] + " " + words[random.IntN(len(words))]
		}
		rows := map[int64]*Message{}
		one := func() *Message {
			ids := slices.Sorted(func(yield func(int64) bool) {
				for id := range rows {
					if !yield(id) {
						return
					}
				}
			})
			return rows[ids[random.IntN(len(ids))]]
		}
		for step := range 1500 {
			switch choice := random.IntN(20); {
			case choice < 11 || len(rows) < 5:
				message := post(t, int64(random.IntN(4)), sentence())
				rows[message.PrimaryKey().(int64)] = message
			case choice < 14:
				message := one()
				message.Body = sentence()
				if random.IntN(3) == 0 {
					message.Chat_id = int64(random.IntN(4))
				}
				if err := message.Update(); err != nil {
					t.Fatal(err)
				}
			case choice < 16:
				message := one()
				if err := message.Delete(); err != nil {
					t.Fatal(err)
				}
				delete(rows, message.PrimaryKey().(int64))
			case choice == 16:
				if _, err := (Message{}).DB(t.Context()).PackSearchIndexes(); err != nil {
					t.Fatal(err)
				}
			default:
				searches := []string{"fred", "dag", "kaffe", "E K", "nej", "dag fred", "møde KAF", "nej dag"}
				text, chats, limit := searches[random.IntN(len(searches))], []int64{1, 3}, 1+random.IntN(60)
				var want []int64
				for id, row := range rows {
					found := slices.Contains(chats, row.Chat_id)
					for _, word := range strings.Fields(strings.ToLower(text)) {
						found = found && strings.Contains(strings.ToLower(row.Body), word)
					}
					if found {
						want = append(want, id)
					}
				}
				slices.Sort(want)
				slices.Reverse(want)
				want = want[:min(limit, len(want))]
				query := Message{}.DB(t.Context())
				var got []int64
				for _, message := range query.SearchEncrypted("body", text, limit, chats...) {
					got = append(got, message.PrimaryKey().(int64))
				}
				if query.Err() != nil || !slices.Equal(got, want) {
					t.Fatalf("step %d: %q found %v, want %v; error = %v", step, text, got, want, query.Err())
				}
			}
		}
	})
}

// A row that nobody touches must be found in every search, whatever happens to
// the others in its block, and no row may be found with a text it has lost.
func TestSearchingWhileOthersWrite(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		const writers, each = 4, 40
		for number := range writers * each {
			post(t, 1, fmt.Sprintf("old %d", number))
		}
		post(t, 1, "the steady one")
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		var writing, others sync.WaitGroup
		for writer := range writers {
			writing.Go(func() {
				for number := range each {
					id := int64(writer*each + number + 1)
					message := Message{}.DB(t.Context()).Where("id", id).First()
					message.Body = fmt.Sprintf("new %d", id)
					if err := message.Update(); err != nil {
						t.Error(err)
					}
					if number%4 == 0 {
						if err := message.Delete(); err != nil {
							t.Error(err)
						}
					}
				}
			})
		}
		for range 2 {
			others.Go(func() {
				for ctx.Err() == nil {
					if _, err := (Message{}).DB(t.Context()).PackSearchIndexes(); err != nil {
						t.Error(err)
						return
					}
				}
			})
		}
		searches, missed := 0, 0
		others.Go(func() {
			for ctx.Err() == nil {
				query := Message{}.DB(t.Context())
				found := query.SearchEncrypted("body", "steady", 5, 1)
				if searches++; query.Err() != nil {
					t.Error(query.Err())
					return
				} else if len(found) != 1 {
					missed++
				}
			}
		})
		writing.Wait()
		stop()
		others.Wait()
		t.Logf("%d searches, %d missed the row", searches, missed)
		if missed > 0 {
			t.Errorf("%d of %d searches missed a row nobody touched", missed, searches)
		}

		wantFound(t, "old", first)
		if _, err := (Message{}).DB(t.Context()).PackSearchIndexes(); err != nil {
			t.Fatal(err)
		}
		want := int64(writers*each*3/4 + 1)
		if rows, members := number(t, pool, inBlocks), number(t, pool, `SELECT count(*) FROM messages WHERE body_block IN (SELECT id FROM search_blocks)`); rows != want || members != want {
			t.Errorf("%d texts in blocks and %d rows that say so, want %d", rows, members, want)
		}
		if found := (Message{}).DB(t.Context()).SearchEncrypted("body", "new", 1000, 1); int64(len(found)) != want-1 {
			t.Errorf("found %d, want %d", len(found), want-1)
		}
	})
}

// interrupted is a connection that runs meanwhile right before the first query
// with text in it.
type interrupted struct {
	DBTX
	text      string
	meanwhile func()
}

func (connection *interrupted) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if meanwhile := connection.meanwhile; meanwhile != nil && strings.Contains(query, connection.text) {
		connection.meanwhile = nil
		meanwhile()
	}
	return connection.DBTX.QueryContext(ctx, query, args...)
}

// The blocks are read at one moment and the other rows at another, so a row that
// moves from one to the other in between is in neither.
func TestARowThatMovesDuringTheSearchIsFound(t *testing.T) {
	onEach(t, func(t *testing.T, pool *sql.DB) {
		search := func(text string, meanwhile func()) {
			t.Helper()
			connection := &interrupted{pool, text, meanwhile}
			query := Message{}.DB(t.Context())
			query.SetDbConn(connection)
			found := query.SearchEncrypted("body", "steady", 5, 1)
			if connection.meanwhile != nil {
				t.Fatalf("no query has %q", text)
			}
			if query.Err() != nil || len(found) != 1 {
				t.Errorf("found %d, error = %v", len(found), query.Err())
			}
		}
		message := post(t, 1, "the steady one")
		search("body_block IS NULL", func() { pack(t, 1) })
		search("SELECT id,body FROM search_blocks", func() {
			if err := edit(t, message.PrimaryKey().(int64), "steady still"); err != nil {
				t.Error(err)
			}
		})
	})
}
