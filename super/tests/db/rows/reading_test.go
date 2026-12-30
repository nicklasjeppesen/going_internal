package rows

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	. "github.com/nicklasjeppesen/going_internal/super/db"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

// ─── Delete ──────────────────────────────────────────────────────────────────

func TestDeleteWithoutConditionsIsAnError(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO projects (id, name) VALUES (1, 'a'), (2, 'b')`)
	execute(t, pool, `INSERT INTO tasks (id, project_id) VALUES (1, 1)`)
	ctx := context.Background()
	count := func(want string) {
		t.Helper()
		if got := text(t, pool, `SELECT COUNT(*) FROM projects`); got != want {
			t.Fatalf("projects = %s, want %s", got, want)
		}
	}

	withoutWith := Task{}.DB(ctx).First()
	for name, remove := range map[string]func() error{
		"a relation that isn't loaded": func() error { return withoutWith.Project().Item().Delete() },
		"Delete":                       func() error { return Project{}.DB(ctx).Delete() },
		"ForceDelete":                  func() error { return Project{}.DB(ctx).ForceDelete() },
		"an empty group": func() error {
			return Project{}.DB(ctx).WhereGroup(func(*Project) {}).Delete()
		},
	} {
		if err := remove(); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	count("2")

	if err := (Project{}).DB(ctx).Where("id", 9).First().Delete(); err != nil {
		t.Errorf("Delete after a First without rows: %v", err)
	}
	if err := (Project{}).DB(ctx).WhereIn("id", nil).Delete(); err != nil {
		t.Errorf("Delete with an empty WhereIn: %v", err)
	}
	count("2")
	if err := (Project{}).DB(ctx).Where("id", ">", 0).Delete(); err != nil {
		t.Fatal(err)
	}
	count("0")
}

func TestDeleteWithoutConditionsKeepsSoftDeletedModels(t *testing.T) {
	pool := setupNotes(t)
	before := text(t, pool, remaining)
	if err := (Note{}).DB(context.Background()).Delete(); err == nil {
		t.Error("Delete without conditions: want an error")
	}
	if err := (Note{}).DB(context.Background()).WithDeleted().ForceDelete(); err == nil {
		t.Error("ForceDelete without conditions: want an error")
	}
	if after := text(t, pool, remaining); after != before {
		t.Errorf("notes = %s, want %s", after, before)
	}
}

// ─── Times ───────────────────────────────────────────────────────────────────

func TestSQLiteComparesTimesAsMoments(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO tasks (id) VALUES (1)`) // created_at is CURRENT_TIMESTAMP, which is UTC
	ctx := context.Background()
	for _, hours := range []int{-8, 0, 1, 10} {
		zone := time.FixedZone("", hours*3600)
		halfAnHourAgo := time.Now().Add(-30 * time.Minute).In(zone)
		if count, err := (Task{}).DB(ctx).Where("created_at", ">", halfAnHourAgo).Count(); err != nil || count != 1 {
			t.Errorf("UTC%+d: created after half an hour ago = %d, %v", hours, count, err)
		}
		if count, err := (Task{}).DB(ctx).Where("created_at", "<", halfAnHourAgo).Count(); err != nil || count != 0 {
			t.Errorf("UTC%+d: created before half an hour ago = %d, %v", hours, count, err)
		}

		due := time.Date(2026, 7, 1, 1, 30, 0, 0, zone)
		task := Task{}.DB(ctx).First()
		task.Due = due
		if err := task.Update(); err != nil {
			t.Fatal(err)
		}
		if count, _ := (Task{}).DB(ctx).Where("due", due.In(time.FixedZone("", 7200))).Count(); count != 1 {
			t.Errorf("UTC%+d: the same moment in another zone isn't found", hours)
		}
	}
	if got := text(t, pool, `SELECT due || '' FROM tasks`); got != "2026-06-30 15:30:00+00:00" {
		t.Errorf("due is stored as %q", got)
	}
}

// ─── Values that don't fit ───────────────────────────────────────────────────

func TestColumnsOfOtherTypesAreConverted(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `DROP TABLE tasks`)
	execute(t, pool, `CREATE TABLE tasks (id INTEGER PRIMARY KEY, status TEXT, note BLOB, priority, score NUMERIC, done BOOLEAN, due TIMESTAMP, project_id INTEGER, created_at TEXT, updated_at TEXT DEFAULT CURRENT_TIMESTAMP)`)
	execute(t, pool, `INSERT INTO tasks (note, score) VALUES (x'6869', 10)`)
	task := Task{}.DB(context.Background()).First()
	if task.Err() != nil || task.Score != 10 || task.Note != "hi" || !task.Created_at.IsZero() || task.Updated_at.IsZero() {
		t.Errorf("task = %v %q %v %v, %v", task.Score, task.Note, task.Created_at, task.Updated_at, task.Err())
	}
	if saved, err := (Task{Status: "x"}).DB(context.Background()).Save(); err != nil || saved.Id != 2 {
		t.Errorf("Save: id %d, %v", saved.Id, err)
	}

	// What can't be converted is an error, and isn't overwritten.
	execute(t, pool, `UPDATE tasks SET priority = 'high', updated_at = 'yesterday' WHERE id = 1`)
	task = Task{}.DB(context.Background()).Where("id", 1).First()
	if err := task.Err(); err == nil || !strings.Contains(err.Error(), "priority") || !strings.Contains(err.Error(), "updated_at") {
		t.Errorf("Err = %v", err)
	}
	task.Status = "y"
	if err := task.Update(); err == nil {
		t.Error("Update with a value that couldn't be read: want an error")
	}
	if err := task.SetValue("priority", "high"); err == nil {
		t.Error("SetValue with a text in an int64: want an error")
	}
}

func TestNullReplacesTheOldValue(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO tasks (id, note, priority, done) VALUES (1, 'secret', 3, 1), (2, NULL, NULL, NULL)`)
	ctx := context.Background()
	query := Task{}.DB(ctx).OrderBy("id")
	query.First()
	if row := query.Get()[1]; row.Note != "" || row.Priority != 0 || row.Done {
		t.Errorf("row 2 has the values of row 1: %q %d %v", row.Note, row.Priority, row.Done)
	}
	task := Task{}.DB(ctx).Where("id", 1).First()
	execute(t, pool, `UPDATE tasks SET note = NULL`)
	if again := task.DB(ctx).Where("id", 1).First(); again.Note != "" {
		t.Errorf("note = %q after it became NULL", again.Note)
	}
}

// ─── Pagination and Select ───────────────────────────────────────────────────

func TestPaginateWithAnImpossibleSize(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO projects (id) VALUES (1), (2), (3)`)
	for _, size := range []int{0, -1, -5} {
		page := Project{}.DB(context.Background()).OrderBy("id").Paginate(1, size)
		if len(page.Items) != 1 || !page.HasNext || page.PerPage != 1 {
			t.Errorf("Paginate(1, %d): %d rows, next %v", size, len(page.Items), page.HasNext)
		}
		if after := (Project{}).DB(context.Background()).After("id", 1, size); len(after.Items) != 1 || after.NextCursor != 2 {
			t.Errorf("After with size %d: %d rows, cursor %d", size, len(after.Items), after.NextCursor)
		}
	}
}

func TestSelectWithArguments(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO projects (id, name) VALUES (1, 'a'), (2, 'b')`)
	rows, err := Project{}.DB(context.Background()).Select(`SELECT id FROM projects WHERE name = ? AND created_at > ?`, "b", time.Now().Add(-time.Minute))
	if err != nil || len(rows) != 1 || rows[0]["id"] != int64(2) {
		t.Errorf("rows = %v, %v", rows, err)
	}
}

// ─── Callbacks ───────────────────────────────────────────────────────────────

var errStop = errors.New("stop")

type Audited struct {
	ActiveRecord[*Audited]
	Name string
}

func (_audited Audited) DB(ctx context.Context) *Audited {
	audited := &_audited
	audited.Table = "projects"
	audited.Columns = Columns{"name": &audited.Name}
	audited.ParentDB = CreateORM(ctx, audited)
	return audited
}

func (audited *Audited) BeforeSave(ctx context.Context) error {
	if TxFrom(ctx) == nil {
		return errStop
	}
	return nil
}

func TestCallbacksAreInTheTransactionOfWithTx(t *testing.T) {
	pool := setup(t)
	transaction, err := pool.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback()
	if _, err := (Audited{}).DB(context.Background()).WithTx(transaction).Save(); err != nil {
		t.Error(err)
	}
}

// ─── Times in text columns ───────────────────────────────────────────────────

type Meeting struct {
	ActiveRecord[*Meeting]
	Start     time.Time
	End       *time.Time
	DeletedAt *time.Time
}

func (_meeting Meeting) DB(ctx context.Context) *Meeting {
	meeting := &_meeting
	meeting.Table = "meetings"
	meeting.Columns = Columns{"start": &meeting.Start, "end_time": Nullable(&meeting.End), "deleted_at": SoftDelete(&meeting.DeletedAt)}
	meeting.ParentDB = CreateORM(ctx, meeting)
	return meeting
}

func TestTimesInTextColumns(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `CREATE TABLE meetings (id INTEGER PRIMARY KEY, start TEXT, end_time TEXT, deleted_at TEXT, created_at TEXT DEFAULT CURRENT_TIMESTAMP, updated_at TEXT DEFAULT CURRENT_TIMESTAMP)`)
	ctx := context.Background()
	start := time.Date(2026, 7, 1, 15, 14, 15, 0, time.FixedZone("", 7200))
	end := start.Add(time.Hour)
	saved, err := Meeting{Start: start, End: &end}.DB(ctx).Save()
	if err != nil || saved.Created_at.IsZero() {
		t.Fatalf("Save: created_at %v, %v", saved.Created_at, err)
	}
	if err := saved.Delete(); err != nil {
		t.Fatal(err)
	}
	found := Meeting{}.DB(ctx).OnlyDeleted().First()
	if found.Err() != nil || !found.Start.Equal(start) || found.End == nil || !found.End.Equal(end) || found.DeletedAt == nil {
		t.Errorf("found = %v %v %v, %v", found.Start, found.End, found.DeletedAt, found.Err())
	}

	execute(t, pool, `UPDATE meetings SET deleted_at = NULL, end_time = 'later'`)
	if err := (Meeting{}).DB(ctx).First().Err(); err == nil || !strings.Contains(err.Error(), "end_time") {
		t.Errorf("Err = %v", err)
	}
	if err := found.SetValue("start", "2026-01-02 03:04"); err != nil || found.Start.Minute() != 4 {
		t.Errorf("SetValue: %v, %v", found.Start, err)
	}
}
