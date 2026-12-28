package rows

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	. "github.com/nicklasjeppesen/going_internal/super/db"
)

const taskOne = `SELECT status || '/' || note || '/' || priority FROM tasks WHERE id = 1`

func oneTask(t *testing.T) *sql.DB {
	pool := setup(t)
	execute(t, pool, `INSERT INTO tasks (status, note, priority) VALUES ('open', 'a', 1)`)
	return pool
}

func update(t *testing.T, model interface{ Update() error }) {
	t.Helper()
	if err := model.Update(); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateKeepsWhatOthersChanged(t *testing.T) {
	ctx := context.Background()
	for name, load := range map[string]func() *Task{
		"First": func() *Task { return Task{}.DB(ctx).First() },
		"Get":   func() *Task { return Task{}.DB(ctx).Get()[0] },
		"copy":  func() *Task { return Task{}.DB(ctx).First().DB(ctx) },
	} {
		t.Run(name, func(t *testing.T) {
			pool := oneTask(t)
			one, other := load(), load()
			one.Status = "done"
			update(t, one)
			other.Note = "b"
			update(t, other)
			if got := text(t, pool, taskOne); got != "done/b/1" {
				t.Errorf("row = %s, want done/b/1", got)
			}
		})
	}
}

func TestUpdateAfterSaveKeepsWhatOthersChanged(t *testing.T) {
	pool := setup(t)
	task := Task{}.DB(context.Background())
	task.Status, task.Note = "open", "a"
	if _, err := task.Save(); err != nil {
		t.Fatal(err)
	}
	execute(t, pool, `UPDATE tasks SET status = 'done'`)
	task.Note = "b"
	update(t, task)
	if got := text(t, pool, taskOne); got != "done/b/0" {
		t.Errorf("row = %s, want done/b/0", got)
	}
}

func TestRelatedModelsAlsoOnlyWriteChanges(t *testing.T) {
	pool := oneTask(t)
	execute(t, pool, `INSERT INTO projects (name) VALUES ('p')`)
	execute(t, pool, `UPDATE tasks SET project_id = 1, due = NULL`)
	project := Project{}.DB(context.Background()).With("OpenTasks").First()
	task := project.OpenTasks().Items()[0]
	execute(t, pool, `UPDATE tasks SET status = 'done'`)
	task.Note = "b"
	update(t, task)
	if got := text(t, pool, taskOne); got != "done/b/1" {
		t.Errorf("row = %s, want done/b/1", got)
	}
}

func TestChangingBackIsAChange(t *testing.T) {
	ctx := context.Background()
	for name, write := range map[string]func(task *Task) error{
		"model": func(task *Task) error { return task.Update() },
		"copy":  func(task *Task) error { return task.DB(ctx).Update() }, // the pattern inside a transaction
		"transaction": func(task *Task) error {
			return Transaction(ctx, func(ctx context.Context) error { return task.DB(ctx).Update() })
		},
	} {
		t.Run(name, func(t *testing.T) {
			pool := oneTask(t)
			task := Task{}.DB(ctx).First()
			for _, status := range []string{"done", "open", "done", "open"} {
				task.Status = status
				if err := write(task); err != nil {
					t.Fatal(err)
				}
				if got := text(t, pool, `SELECT status FROM tasks`); got != status {
					t.Fatalf("status = %s, want %s", got, status)
				}
			}
		})
	}
}

func TestChangingBackInTheSameTransaction(t *testing.T) {
	pool := oneTask(t)
	err := Transaction(context.Background(), func(ctx context.Context) error {
		task := Task{}.DB(ctx).First()
		task.Status = "done"
		update(t, task)
		task.Status = "open"
		return task.Update()
	})
	if got := text(t, pool, `SELECT status FROM tasks`); err != nil || got != "open" {
		t.Errorf("status = %s (%v), want open", got, err)
	}
}

func TestUpdateAfterARollbackWritesAgain(t *testing.T) {
	pool := oneTask(t)
	ctx := context.Background()
	task := Task{}.DB(ctx).First()
	task.Status = "done"
	Transaction(ctx, func(ctx context.Context) error {
		update(t, task.DB(ctx))
		return context.Canceled // roll back
	})
	if got := text(t, pool, `SELECT status FROM tasks`); got != "open" {
		t.Fatalf("status = %s after the rollback", got)
	}
	update(t, task)
	if got := text(t, pool, `SELECT status FROM tasks`); got != "done" {
		t.Errorf("status = %s, want done", got)
	}
}

func TestModelThatWasNotLoadedWritesEverything(t *testing.T) {
	pool := oneTask(t)
	ctx := context.Background()
	execute(t, pool, `INSERT INTO tasks (status, note, priority) VALUES ('late', 'x', 9)`)

	task := Task{}.DB(ctx)
	task.Id, task.Status = 1, "done"
	update(t, task)
	if got := text(t, pool, taskOne); got != "done//0" {
		t.Errorf("row = %s, want done//0", got)
	}

	other := Task{}.DB(ctx).Where("id", 2).First()
	other.Id = 1 // now it is another row
	update(t, other)
	if got := text(t, pool, taskOne); got != "late/x/9" {
		t.Errorf("row = %s, want late/x/9", got)
	}
}

func TestUpdateWithoutChangesOnlyTouchesUpdatedAt(t *testing.T) {
	pool := oneTask(t)
	execute(t, pool, `UPDATE tasks SET updated_at = '2020-01-01 00:00:00'`)
	task := Task{}.DB(context.Background()).First()
	execute(t, pool, `UPDATE tasks SET status = 'done', note = 'b', priority = 2`)
	update(t, task)
	if got := text(t, pool, taskOne); got != "done/b/2" {
		t.Errorf("row = %s", got)
	}
	if got := text(t, pool, `SELECT updated_at > '2025' FROM tasks`); got != "1" {
		t.Error("updated_at was not written")
	}
}

// Values that are changed in place, not replaced.
func TestChangesInsideACastAreSeen(t *testing.T) {
	pool := setup(t)
	execute(t, pool, customersTable)
	ctx := context.Background()
	deletedAt, nickname := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), "An"
	customer := newCustomer(ctx)
	customer.Tags, customer.Settings, customer.DeletedAt, customer.Nickname = []string{"a"}, map[string]any{"dark": true}, &deletedAt, &nickname
	if _, err := customer.Save(); err != nil {
		t.Fatal(err)
	}
	loaded := Customer{}.DB(ctx).First()
	loaded.Tags[0] = "b"
	loaded.Settings["dark"] = false
	loaded.Address.City = "Aarhus"
	*loaded.Nickname = "Bo"
	*loaded.DeletedAt = deletedAt.AddDate(1, 0, 0)
	loaded.Code = "x"
	update(t, loaded)
	if got := text(t, pool, `SELECT tags || settings || address || nickname || substr(deleted_at, 1, 4) || code FROM customers`); got != `["b"]{"dark":false}{"street":"","city":"Aarhus"}Bo2027X` {
		t.Errorf("row = %s", got)
	}
}

func TestUnchangedOldEnumValueDoesNotStopAnUpdate(t *testing.T) {
	pool := setup(t)
	execute(t, pool, customersTable)
	execute(t, pool, `INSERT INTO customers (name, status, priority) VALUES ('Anna', 'retired', 1)`)
	customer := Customer{}.DB(context.Background()).First()
	customer.Name = "Bo"
	update(t, customer)
	if got := text(t, pool, `SELECT name || status FROM customers`); got != "Boretired" {
		t.Errorf("row = %s", got)
	}
}

func TestEncryptedColumnsOnlyChangeWhenTheyMust(t *testing.T) {
	pool := setupPatients(t)
	savePatient(t, "Anna", "1")
	const encrypted = `SELECT cpr || cpr_index || phone FROM patients`
	before := text(t, pool, encrypted)
	patient := Patient{}.DB(context.Background()).First()
	patient.Name = "Bo"
	update(t, patient)
	if text(t, pool, encrypted) != before {
		t.Error("an unchanged value was encrypted again")
	}
	patient.Cpr = "2"
	update(t, patient)
	if !(Patient{}).DB(context.Background()).WhereEncrypted("cpr", "2").First().Any() {
		t.Error("the index did not follow the new value")
	}
}

func TestCopiesInParallel(t *testing.T) {
	oneTask(t)
	ctx := context.Background()
	task := Task{}.DB(ctx).First()
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			copied := task.DB(ctx)
			copied.Note = "b"
			if err := copied.Update(); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
}

// ─── Errors that used to be silent ───────────────────────────────────────────

func TestUpdateOfAMissingRowIsAnError(t *testing.T) {
	pool := oneTask(t)
	ctx := context.Background()
	task := Task{}.DB(ctx).First()
	execute(t, pool, `DELETE FROM tasks`)
	task.Status = "done"
	if err := task.Update(); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("deleted row: %v", err)
	}
	if err := (Task{}).DB(ctx).Where("id", 9).First().Update(); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("row that wasn't found: %v", err)
	}
	if err := task.Delete(); err != nil {
		t.Errorf("deleting it again: %v", err)
	}
}

func TestLimitAndOffset(t *testing.T) {
	pool := threeTasks(t)
	ctx := context.Background()
	offset := Task{}.DB(ctx).OrderBy("id").OffSet(1)
	if rows := offset.Get(); offset.Err() != nil || len(rows) != 2 || rows[0].Id != 2 {
		t.Errorf("OffSet alone: %d rows, %v", len(rows), offset.Err())
	}
	first := Task{}.DB(ctx).OrderBy("id").Limit(2).OffSet(1).First()
	if first.Err() != nil || first.Id != 2 {
		t.Errorf("First with Limit and OffSet: id = %d, %v", first.Id, first.Err())
	}
	if err := (Task{}).DB(ctx).OrderByDesc("id").Limit(1).Delete(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, statuses); got != "open,open" {
		t.Errorf("after Delete with Limit: %s", got)
	}
}

func TestUnknownRelationIsReported(t *testing.T) {
	oneTask(t)
	ctx := context.Background()
	for _, name := range []string{"Projekt", "GetTable", "Update", "Where", ""} {
		task := Task{}.DB(ctx).With(name).First()
		if err := task.Err(); err == nil || !strings.Contains(err.Error(), `With("`+name+`")`) || !task.Any() {
			t.Errorf("First with %q: %v", name, err)
		}
		query := Task{}.DB(ctx).With(name)
		if rows := query.Get(); query.Err() == nil || len(rows) != 1 {
			t.Errorf("Get with %q: %d rows, %v", name, len(rows), query.Err())
		}
	}
}

func TestUpdateExistingPivot(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `CREATE TABLE label_project (project_id INTEGER, label_id INTEGER, colour TEXT)`)
	execute(t, pool, `INSERT INTO projects (name) VALUES ('p')`)
	execute(t, pool, `INSERT INTO label_project VALUES (1, 1, 'red'), (1, 2, 'red'), (2, 1, 'red')`)
	stickers := Project{}.DB(context.Background()).First().Stickers()
	if err := stickers.UpdateExistingPivot(map[any]map[string]any{2: {"colour": "blue"}}); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, `SELECT group_concat(colour) FROM label_project`); got != "red,blue,red" {
		t.Errorf("colours = %s", got)
	}
	if err := stickers.UpdateExistingPivot(map[any]map[string]any{9: {"colour": "blue"}}); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("missing pivot row: %v", err)
	}
	if err := stickers.UpdateExistingPivot(map[any]map[string]any{2: {"colour = 'x' --": "blue"}}); err == nil {
		t.Error("a pivot column that isn't a name: want an error")
	}
}
