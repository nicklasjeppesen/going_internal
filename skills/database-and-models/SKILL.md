---
name: database-and-models
description: Builds ORM rows, casts, encrypted columns, soft delete, callbacks, rich models that save themselves, reads, transactions, pagination and SQL migrations with rollback on Going's ORM (SQLite or PostgreSQL), with the Going ORM pitfalls to avoid. Use when adding or changing a table, a migration, a row under models/db, a model or a read, when a column must be encrypted, or when deleted rows must be kept.
---

# Database, models and migrations

Going's docs: `.agents/skills/writing-going-apps/scripts/going-docs.sh db` (and `db/relationship`, `db/schema`).

## Rows

A row follows `internal/app/models/db/user.go` exactly: the struct embeds `ActiveRecord[*Model]`, a
value-receiver `DB(ctx)` sets `Table`, `Columns` and `ParentDB` (`CreateORM(ctx, row)`), and `columns()` maps each
column to a field. Relations use the aliases in `models/db/modelbase.go` (`BelongsTo`, `HasMany`, `HasOne`,
`BelongsToMany`, `BelongsToMorph`, `HasManyMorph`).

- Query: `Post{}.DB(ctx).Where("id", id).First()` (`IsEmpty()` when not found), `.Get()`, `.OrderBy(…)`,
  `.WhereIn("id", ids)` (`ids` is a `[]any`), `.With("Author")`, `.WithCount(…)`, `.Count()`, `.Exists()`.
- Insert: `Post{…}.DB(ctx)` with **every** field set, then `Save()`. Change: load it, change fields, `Update()`.
  Remove: `Delete()`.
- **`Or` belongs to the condition right before it** (from v0.1.23): `Where(a).Where(b).Or(c)` is `a AND (b OR c)`.
  For anything else, use a group:

  ```go
  Post{}.DB(ctx).Where("team_id", id).WhereGroup(func(query *Post) {
  	query.Where("status", StatusDraft).Where("author_id", userID)
  }).OrGroup(func(query *Post) { query.Where("status", StatusPublished) })
  // team_id = ? AND ((status = ? AND author_id = ?) OR (status = ?))
  ```
- Paginate: `Post{}.DB(ctx).OrderByDesc("id").Paginate(r.PageNumber(), 20)` gives a `db.Page` (`Items`,
  `HasNext`, `NextPage()`); `r.PageURL(n)` and `r.Paginated(page)` build links and JSON. Always order before you
  paginate, with a unique tie-breaker.

## Column types, casts and NULL (from v0.1.19)

An app whose `go.mod` names an older Going has none of this: upgrade it first (`upgrading-going`).

- `string`, `int64`, `float64`, `bool` and `time.Time` fields map with just `&row.Field`. Any other type needs a cast
  in `columns()`, and panics on read without one. PostgreSQL's `NUMERIC` goes in a `float64` and `UUID` in a `string`
  (from v0.1.29):

  ```go
  "status":     Enum(&post.Status, StatusDraft, StatusPublished), // type Status string, or int/int64
  "settings":   JSON(&post.Settings),                             // struct, slice or map in a TEXT/JSONB column
  "closed_at":  Nullable(&post.ClosedAt),                         // *time.Time, nil is NULL
  "deleted_at": SoftDelete(&post.DeletedAt),                      // *time.Time, see Soft delete
  ```

- `Enum`: `Save`/`Update` return an error for a value that isn't listed, also an unset `""`/`0`. Any value can be
  read. Prefer text; with `iota` start at 1 and only add values at the end.
- `JSON`: a nil slice, map or pointer is written as NULL, so set an empty one when the column is `NOT NULL`.
- `Nullable` only when "no value" differs from `''`/`0` (`closed_at`, an optional foreign key). A plain field reads
  NULL as its zero value, and `Update()` keeps it NULL until the field is changed.
- **Times are UTC** (on PostgreSQL from v0.1.21, on SQLite from v0.1.29), both what Going writes and `DEFAULT CURRENT_TIMESTAMP`. Show them with
  `.In(location)`. A `DATE` column gets the date in UTC, so make dates in UTC
  (`time.Date(year, month, day, 0, 0, 0, 0, time.UTC)`), never from a local midnight. Raw SQL isn't converted: pass
  `moment.UTC()`.
- Query NULL with `.WhereNull("closed_at")` / `.WhereNotNull("closed_at")` (also on `HasMany`, `HasOne` and
  `BelongsToMany` relations). `Where("closed_at", nil)` never matches.
- Your own cast implements `Cast`: `ToDatabase() (any, error)` and `FromDatabase(value any) error`.

## Encrypted columns (from v0.1.20)

For personal data and secrets that must not be readable in the database or its backups. Text fields only:

```go
"cpr":       Encrypted(&patient.Cpr),  // TEXT
"cpr_index": BlindIndex(&patient.Cpr), // TEXT, only when you search for it
```

- Needs `DB_ENCRYPTION_KEYS` in the environment: `art key:encryption` puts one in `.env` (from v0.1.25), and elsewhere
  it is made with `openssl rand -base64 32`. Without the key the data is lost.
  Several keys are separated by commas: the first encrypts, all of them decrypt and search.
- Hide the field with `json:"-"`: `ToJson()` shows the plain text.
- **Search** with `.WhereEncrypted("cpr", value)`, naming the encrypted column, not the index. Exact matches only, and
  case counts: normalise the text the same way before saving and searching. `Where`, `WhereIn`, `Or`, `OrderBy` and
  `CountBy` on the column fail the query; `WhereNull`/`WhereNotNull` work.
- To search on a part that is always the same (the last four digits), give it its own field with `Encrypted` and
  `BlindIndex`. For words in a text see "Searching in encrypted texts". There is no `LIKE`.
- The index shows which rows share a value, so never use it for a field with few possible values. Its column must
  allow `NULL` (an empty text has no index). That is an exception to "every column `NOT NULL`" below. `UNIQUE` works.
- Never rename the table or the column: the values can't be read afterwards. Existing plain text isn't encrypted for
  you: add a new column and copy it over in Go.

## Searching in encrypted texts (from v0.1.35)

For finding a word, or a part of one, in an `Encrypted` column (messages, notes). `SearchIndex` keeps the texts of up to
500 rows together in one encrypted block, which a search reads instead of every row. It uses little memory, and 50,000
messages take about 0.05 seconds.

```go
"chat_id":    &message.ChatId,
"body":       Encrypted(&message.Body),
"body_block": SearchIndex(&message.Body, &message.ChatId), // with the group: who may see the row
```

The migration. `search_blocks` is made once for the app, from `db.SearchSchema("sqlite")` or `("Postgres")`, and each
index has a column and two indexes:

```sql
ALTER TABLE messages ADD COLUMN body_block BIGINT;
CREATE INDEX messages_body_block ON messages (body_block) WHERE body_block IS NOT NULL;
CREATE INDEX messages_body_loose ON messages (chat_id, id) WHERE body_block IS NULL;
```

```go
query := Message{}.DB(ctx).With("User").Where("hidden", false)
messages := query.SearchEncrypted("body", "bear book", 50, chatIDs...) // the newest 50 with both words
if err := query.Err(); err != nil {
```

- **The groups are the access check**: give the ids of those the user may see, looked up on the server. Without any,
  nothing is found. The group is an `int64` field with a column of its own, never `NULL`. Leave it out of `SearchIndex` only
  when everybody may see every row.
- **Every word must be in the text**, in any order, and it may be a part of a longer one: `bear book` finds "The bears'
  book" (from v0.1.36; before, the search had to be in the text in one piece). Case doesn't matter. Words are split at
  spaces only, so `bear, book` looks for `bear,` with the comma. It knows no grammar and no typos: `bears` doesn't find
  "bear".
- The query's conditions and `With` count, its `OrderBy`, `Limit` and `OffSet` don't.
- **Add a job** that calls `Message{}.DB(job.Ctx()).PackSearchIndexes()` every five minutes. New and changed rows are
  found right away, but one by one, until it has put them in a block. The first time it takes every row there is: some
  seconds for 50,000. It also repairs what raw SQL and `ON DELETE CASCADE` did.
- `Update()` and `Delete()` take the old text out of its block in the same transaction. Raw SQL doesn't, until the job
  has run: change searched rows through the model.
- A table with a trigger that sets `updated_at` gets a new one when the job runs. Going sets it itself: drop the trigger.
- The blocks are a copy. `DELETE FROM search_blocks`, and the job makes them again.

## Soft delete (from v0.1.23)

When deleted rows must be possible to get back, map a `*time.Time` with `SoftDelete`, on a column that allows `NULL`
(`deleted_at TIMESTAMP NULL`). Never filter on `deleted_at` yourself:

- `Delete()` marks the row, `Restore()` brings it back and `ForceDelete()` removes it. On a query they work on every row
  it matches.
- `Get`, `First`, `Count`, `Exists`, `CountBy`, `Paginate` and relations to the row leave deleted ones out.
  `.WithDeleted()` includes them and `.OnlyDeleted()` finds nothing else, also inside a relation method:
  `post.BelongsTo(User{}.DB(post.GetCtx()).WithDeleted())`.
- Raw SQL in `infrastructure` sees them: write `deleted_at IS NULL` there.
- `UNIQUE` counts them. Use `CREATE UNIQUE INDEX … WHERE deleted_at IS NULL` for a value that may be used again.
- What belongs to a deleted row stays: decide what happens to it. `ON DELETE CASCADE` only runs with `ForceDelete()`.
- Empty the trash in a nightly job:
  `Post{}.DB(ctx).OnlyDeleted().Where("deleted_at", "<", time.Now().AddDate(0, 0, -30)).ForceDelete()`.

## Callbacks (from v0.1.20)

`BeforeSave`, `BeforeCreate`, `BeforeUpdate` and `BeforeDelete` on the **row** (`models/db`) run right before the
write, what they change is written, and an error stops it:

```go
func (user *User) BeforeSave(ctx context.Context) error {
	user.Email = strings.ToLower(strings.TrimSpace(user.Email))
	return nil
}
```

- Use them only to keep the row itself right however it is written: normalise a text, set a default, make a slug.
  Behaviour, access and domain events stay in the model, and side effects in listeners. There are no After callbacks.
- `Save()` runs `BeforeSave`, `BeforeCreate`; `Update()` runs `BeforeSave`, `BeforeUpdate`; `Delete()` and
  `ForceDelete()` on a loaded row run `BeforeDelete`. A `Delete()` on a query, raw SQL and `Attach`/`Detach` run none.
- On the rich model around the row they never run. Use a pointer receiver, or the changes are lost. A method with one
  of the names but another signature makes the write fail.
- `ctx` follows `db.Transaction`. A callback can't write its own row: just change the fields.

## Models save themselves

- A model (`internal/app/models/<area>`) wraps the row and has the behaviour: its methods change it and record
  domain events; one that changes nothing returns false.
- The controller calls the model, which saves itself and publishes in the save: `post.Edit(form)`,
  `post.Save(ctx, events)` = row + `events.PublishAll(ctx, post.ReleaseEvents()...)` in one `db.Transaction`. No
  repository, no command, no service.
- Reads are plain functions in the model package that return the model (`postmodel.Find(ctx, id)`,
  `postmodel.Recent(ctx, 20)`), so templates call the same methods the behaviour uses.
- The model trims text where it saves, or the row does in `BeforeSave` (controllers never trim).

## Data access

- **ORM first**: rows and relations (`With`, `BelongsToMany` + pivot table, `WithCount`), `WhereIn` on ids,
  `Count`/`Exists`. Prefer relations over hand-written INSERT/UPDATE/DELETE (`HasMany.Save`,
  `BelongsToMany.Attach`/`Detach`).
- **Raw SQL lives only in `internal/app/infrastructure`**, behind a small, named interface in
  `internal/app/contracts` that the container binds (not a general "run this SQL"), and the model takes it as a
  parameter. Models and rows use only the ORM: no SQL text, no `db.Conn`/`Pool`/`Select`, nothing from
  `database/sql` except `sql.ErrNoRows`. Then another database only needs new implementations there. Bind every
  value with `?` placeholders and allow-list any user-chosen sort column.
- Binary content (an image, an upload) goes in a file storage interface, not in a column.
- **Every table with its own data has an `id`** (plus `created_at`, `updated_at`), with its natural key as a
  `UNIQUE`, so the ORM writes it. An upsert is find, then `Update()` or `Save()`, in one `db.Transaction`. Pure
  pivot tables without data have no id and are written with a `BelongsToMany` relation's `Attach`/`Detach`.
- A row field can't be called `Value` (it is the ORM's own method): use `Content` for a `value` column.
- Load many at once: one `WhereIn` per kind of related row, never a query per row.
- Every column `NOT NULL` with `''`/`0` as "none", except one mapped with `Nullable`.

## Transactions

- `db.Transaction(ctx, func(ctx context.Context) error {…})` puts the tx in ctx; rows built with `X{}.DB(ctx)`
  inside it, and infrastructure's SQL on `db.Conn(ctx)`, use it. **Load the rows you change inside the
  transaction**, with the transaction's ctx.
- **Never write on `db.Pool()` inside a transaction** (SQLite's one writer would wait on itself), and never use the ctx
  from outside it: that takes one more connection, and when all of them are taken like that, the app waits on itself.
- **On SQLite those who write stand in line**, one at a time, and a transaction has its turn until it is over. Keep mail,
  outside requests and other slow work out of it: after 5 seconds the others fail with "database is locked". Raw SQL that
  changes something goes in a `db.Transaction` too, since on its own it doesn't stand in the line and can wait long.
- **A new value that depends on the old one** (`Stock--`, a balance, "is there room for one more") needs
  `.LockForUpdate()` on the read, inside a transaction, on PostgreSQL. Without it two at once read the same value, and one
  of the changes is lost. `Update()` only keeps changes to different columns apart. Lock several rows in the same order
  everywhere (by id), or two can wait for each other, and PostgreSQL stops one of them with an error.
- What must happen after commit (deleting a file on disk, sending a mail) goes in `db.AfterCommit` or in an event
  listener.

## Migrations

- Plain SQL in `internal/database/migrations/scripts/`, named `YYYYMMDDHHMMSS_<name>.sql` (`art make:migration`),
  run by `art migrate` (the template doesn't run them at start-up). Going records migrations by **filename**.
- What it does goes under `-- +up`, and how to undo it under `-- +down` (from v0.1.20):

  ```sql
  -- +up
  ALTER TABLE posts ADD COLUMN slug TEXT NOT NULL DEFAULT '';
  -- +down
  ALTER TABLE posts DROP COLUMN slug;
  ```

- `art migrate:rollback` undoes everything the last `art migrate` ran, `--step=N` the last N migrations, and
  `art migrate:status` shows what has run. A rollback deletes the data in what it drops: never run one on a real
  database without asking.
- A file with markers runs in a transaction, so a failing one leaves nothing behind. `-- +no-transaction` turns that
  off, for `PRAGMA foreign_keys` (an error without it) and PostgreSQL's `CONCURRENTLY`.
- A file without markers runs as before: all of it, without a transaction, and it can't be rolled back.
- A comment on top saying what the table is; `id INTEGER PRIMARY KEY AUTOINCREMENT` first, `created_at` and
  `updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP` last; indexes and any fixed default rows. Sample data goes
  in a seeder, never in a migration.
- **A migration that has run anywhere shared is never edited**; a change is a new migration. (Adding the
  markers and a `-- +down` to an old one is fine: it doesn't run again.) Before the first
  deploy you may squash them into one file per table, written as the table is now.
- SQLite can't change a CHECK or drop a column with a `REFERENCES`: rebuild the table (create `x_new`, copy, drop,
  rename) in a new migration; if other tables reference it, add `-- +no-transaction` and start with
  `PRAGMA foreign_keys = OFF`.
- Try a migration on a copy of the database before it reaches the real one:
  `sqlite3 internal/data/app.db ".backup /tmp/copy.db" && DB_PATH=/tmp/copy.db art migrate`, and then
  `DB_PATH=/tmp/copy.db art migrate:rollback`. Never run the file with `sqlite3`: it would run `-- +down` too.

## Going ORM gotchas (checked against v0.1.26)

- `Save()` always inserts, also on a row loaded with `First()` — use `Update()` for changes, or you get a duplicate.
- `Save()` never writes the `id` column: design so a row never needs a chosen id (save it, then point at its id).
- `Save()` writes every column: set all fields (also enum-like ones) first, or a `CHECK` fails.
- **`Update()` writes only the columns you changed on a loaded row** (from v0.1.23), so others' changes to the same row
  survive. On a row you didn't load it writes them all and empties the rest: always load it first.
- `Update()` returns an error for a row that doesn't exist: `errors.Is(err, sql.ErrNoRows)`.
- **Column names and operators are checked** (from v0.1.23): `OrderBy("name DESC")` and `OrderBy("RANDOM()")` fail the
  query. Write `OrderByDesc("name")`, and other expressions as raw SQL in `infrastructure`.
- A field's type has to match its column: a `TIMESTAMP` column needs a `time.Time` and a `BOOLEAN` one a `bool`, or
  the field is empty, with the reason in the log and in `Err()` (before v0.1.29 it panicked). `Update()` sets `updated_at`. There is no cast for `[]byte`/BLOB.
- **A failed read looks like "not found"**: `First()` logs the SQL error and gives the empty row, `Get()` an empty
  list. `Err()` tells them apart: `row.Err()` after `First()`, and `query.Err()` after `query.Get()` or
  `query.Paginate(…)` (keep the query in a variable). It covers `With`/`WithCount` and unreadable casts too. Writes
  (`Save`, `Update`, `Delete`) return their error; check it.
- `DB_CONNECTION` is `sqlite` or `Postgres` with a capital P; `postgres` panics.
- `Delete()` on a query that isn't a loaded row deletes everything it matches: check `IsEmpty()` before `row.Delete()`.
  Without conditions it is an error (from v0.1.29; before, it emptied the table), also as
  `post.Author().Item().Delete()` when the relation wasn't loaded with `With`. To empty a table, give a condition every
  row matches: `Where("id", ">", 0)`.
- `Select(query, values…)` gives maps, and belongs in `infrastructure` like other raw SQL.
- `WhereIn` with an empty list matches no rows.
- `GetName()` singularizes by stripping `s`/`es` (`files` → `fil`, `notes` → `not`). Morph relations build column
  names from it, so set `SystemFields.Name` in `DB()` when the table name doesn't singularize cleanly.
- `BelongsToMorph` gives a nil `Item()` for an empty or unknown `*_type`. Keep morph type columns `NOT NULL` with a
  `CHECK`.
- `Attach` on `BelongsTo` and `BelongsToMorph` (from v0.1.29) only sets the foreign key: `Update()` or `Save()` writes
  it. On `BelongsToMany` it writes the pivot row at once, with the pivot's own columns as
  `Attach(map[any]PivotData{id: {"role": "owner"}})` (`PivotData` is in Going's `db/relationship`).
- `With("Name")` calls the model method with exactly that name by reflection. A misspelt one gives an error in `Err()`
  and in the log.
- `SetRelationshipHolder` replaces what was loaded; `GetCtx` panics on a row built without `DB()` (check `ParentDB != nil`).
