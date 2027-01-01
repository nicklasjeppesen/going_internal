package search

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	. "github.com/nicklasjeppesen/going_internal/super/db"
	"github.com/nicklasjeppesen/going_internal/super/db/drivers"
	relations "github.com/nicklasjeppesen/going_internal/super/db/relationship"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

// Test keys: 32 equal bytes, never used for anything else.
var (
	firstKey  = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	secondKey = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
)

type Message struct {
	ActiveRecord[*Message]
	Body    string
	Chat_id int64
	User_id int64
	Hidden  int64
}

func (_message Message) DB(ctx context.Context) *Message {
	message := &_message
	message.Table = "messages"
	message.Columns = Columns{
		"body":       Encrypted(&message.Body),
		"body_block": SearchIndex(&message.Body, &message.Chat_id),
		"chat_id":    &message.Chat_id,
		"user_id":    &message.User_id,
		"hidden":     &message.Hidden,
	}
	message.ParentDB = CreateORM(ctx, message)
	return message
}

func (message *Message) User() *relations.BelongsTo[*User] {
	return message.BelongsTo(User{}.DB(message.GetCtx()))
}

type User struct {
	ActiveRecord[*User]
	Name string
}

func (_user User) DB(ctx context.Context) *User {
	user := &_user
	user.Table = "users"
	user.Columns = Columns{"name": &user.Name}
	user.ParentDB = CreateORM(ctx, user)
	return user
}

// Note has two indexes, and neither has a group.
type Note struct {
	ActiveRecord[*Note]
	Title string
	Text  string
}

func (_note Note) DB(ctx context.Context) *Note {
	note := &_note
	note.Table = "notes"
	note.Columns = Columns{
		"title":       Encrypted(&note.Title),
		"title_block": SearchIndex(&note.Title),
		"text":        Encrypted(&note.Text),
		"text_block":  SearchIndex(&note.Text),
	}
	note.ParentDB = CreateORM(ctx, note)
	return note
}

// onEach runs test on SQLite, and on PostgreSQL when GOING_TEST_POSTGRES has the
// connection string of a database. There it makes and drops its tables.
func onEach(t *testing.T, test func(t *testing.T, pool *sql.DB)) {
	t.Helper()
	t.Run("SQLite", func(t *testing.T) {
		t.Setenv("DB_CONNECTION", "sqlite")
		t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "search.db"))
		t.Cleanup(drivers.ResetPools)
		test(t, prepare(t, "sqlite", "INTEGER PRIMARY KEY AUTOINCREMENT"))
	})
	t.Run("Postgres", func(t *testing.T) {
		connectionString := os.Getenv("GOING_TEST_POSTGRES")
		if connectionString == "" {
			t.Skip("GOING_TEST_POSTGRES is not set")
		}
		t.Setenv("DB_CONNECTION", "Postgres")
		for name, setting := range map[string]string{"host": "DB_HOST", "port": "DB_PORT", "user": "DB_USER", "password": "DB_PASS", "dbname": "DB_DATABASE"} {
			value := ""
			for _, field := range strings.Fields(connectionString) {
				if key, given, _ := strings.Cut(field, "="); key == name {
					value = given
				}
			}
			t.Setenv(setting, value)
		}
		t.Cleanup(drivers.ResetPools)
		execute(t, Pool(), `DROP TABLE IF EXISTS search_blocks, messages, users, notes`)
		pool := prepare(t, "Postgres", "BIGSERIAL PRIMARY KEY")
		test(t, pool)
		execute(t, pool, `DROP TABLE IF EXISTS search_blocks, messages, users, notes`)
	})
}

func prepare(t *testing.T, driver, id string) *sql.DB {
	t.Helper()
	t.Setenv("DB_ENCRYPTION_KEYS", firstKey)
	schema, err := SearchSchema(driver)
	if err != nil {
		t.Fatal(err)
	}
	const timestamps = `, created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP, updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP)`
	pool := Pool()
	for _, statement := range []string{
		schema,
		`CREATE TABLE messages (id ` + id + `, body TEXT, body_block BIGINT, chat_id BIGINT, user_id BIGINT, hidden BIGINT DEFAULT 0` + timestamps,
		`CREATE INDEX messages_body_block ON messages (body_block)`,
		`CREATE INDEX messages_body_loose ON messages (chat_id, id) WHERE body_block IS NULL`,
		`CREATE TABLE users (id ` + id + `, name TEXT` + timestamps,
		`CREATE TABLE notes (id ` + id + `, title TEXT, title_block BIGINT, text TEXT, text_block BIGINT` + timestamps,
	} {
		execute(t, pool, statement)
	}
	return pool
}

func execute(t *testing.T, pool *sql.DB, statement string, arguments ...any) {
	t.Helper()
	if _, err := pool.Exec(Rebind(statement), arguments...); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

func number(t *testing.T, pool *sql.DB, query string, arguments ...any) (value int64) {
	t.Helper()
	if err := pool.QueryRow(Rebind(query), arguments...).Scan(&value); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return value
}

func post(t *testing.T, chat int64, body string) *Message {
	t.Helper()
	message := Message{}.DB(t.Context())
	message.Chat_id, message.Body = chat, body
	saved, err := message.Save()
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func load(t *testing.T, id any) *Message {
	t.Helper()
	message := Message{}.DB(t.Context()).Where("id", id).First()
	if message.Err() != nil || !message.Any() {
		t.Fatalf("message %v wasn't found: %v", id, message.Err())
	}
	return message
}

func pack(t *testing.T, want int) {
	t.Helper()
	if packed, err := (Message{}).DB(t.Context()).PackSearchIndexes(); err != nil || packed != want {
		t.Fatalf("packed %d rows, want %d; error = %v", packed, want, err)
	}
}

// wantFound searches the chats, and checks the texts found and their order.
func wantFound(t *testing.T, text string, chats []int64, want ...string) {
	t.Helper()
	query := Message{}.DB(t.Context())
	var bodies []string
	for _, message := range query.SearchEncrypted("body", text, 50, chats...) {
		bodies = append(bodies, message.Body)
	}
	if query.Err() != nil || !slices.Equal(bodies, want) {
		t.Fatalf("searching for %q found %q, want %q; error = %v", text, bodies, want, query.Err())
	}
}
