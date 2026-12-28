package rows

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"slices"
	"strings"
	"testing"
	"time"

	. "github.com/nicklasjeppesen/going_internal/super/db"
	"github.com/nicklasjeppesen/going_internal/super/db/drivers"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

const statuses = `SELECT group_concat(status, ',') FROM (SELECT status FROM tasks ORDER BY id)`

func threeTasks(t *testing.T) *sql.DB {
	pool := setup(t)
	execute(t, pool, `INSERT INTO tasks (status) VALUES ('open'), ('open'), ('late')`)
	return pool
}

// ─── Update and Delete hit the model's own row ───────────────────────────────

func TestUpdateAfterOrOnlyHitsTheLoadedRow(t *testing.T) {
	pool := threeTasks(t)
	task := Task{}.DB(context.Background()).Where("status", "open").Or("status", "late").First()
	task.Status = "changed"
	if err := task.Update(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, statuses); got != "changed,open,late" {
		t.Fatalf("statuses = %s", got)
	}
}

func TestDeleteAfterOrOnlyHitsTheLoadedRow(t *testing.T) {
	pool := threeTasks(t)
	task := Task{}.DB(context.Background()).Where("status", "open").Or("status", "late").First()
	if err := task.Delete(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, statuses); got != "open,late" {
		t.Fatalf("statuses = %s", got)
	}
}

func TestRepeatedUpdateOfTheColumnQueriedOn(t *testing.T) {
	pool := threeTasks(t)
	task := Task{}.DB(context.Background()).Where("status", "open").First()
	for _, status := range []string{"done", "archived"} {
		task.Status = status
		if err := task.Update(); err != nil {
			t.Fatal(err)
		}
	}
	if got := text(t, pool, statuses); got != "archived,open,late" {
		t.Fatalf("statuses = %s", got)
	}
}

func TestDeleteOnAQueryStillDeletesWhatItMatches(t *testing.T) {
	pool := threeTasks(t)
	if err := (Task{}).DB(context.Background()).Where("status", "open").Delete(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, statuses); got != "late" {
		t.Fatalf("statuses = %s", got)
	}
}

func TestUpdateAndDeleteJoinTheTransaction(t *testing.T) {
	pool := threeTasks(t)
	Transaction(context.Background(), func(ctx context.Context) error {
		first := Task{}.DB(ctx).Where("id", 1).First()
		first.Status = "changed"
		if err := first.Update(); err != nil {
			t.Error(err)
		}
		if err := (Task{}).DB(ctx).Where("id", 2).First().Delete(); err != nil {
			t.Error(err)
		}
		return context.Canceled // roll back
	})
	if got := text(t, pool, statuses); got != "open,open,late" {
		t.Fatalf("statuses = %s", got)
	}
}

// recorder keeps the SQL it is asked to execute.
type recorder struct {
	DBTX
	queries []string
}

func (recorder *recorder) ExecContext(_ context.Context, query string, _ ...any) (sql.Result, error) {
	recorder.queries = append(recorder.queries, query)
	return driver.RowsAffected(1), nil
}

// The Postgres driver has its own SQL; only the statements are checked.
func TestPostgresUpdateAndDeleteOnlyUseTheId(t *testing.T) {
	ctx := context.Background()
	project := &Project{}
	project.Table = "projects"
	project.Columns = Columns{"name": &project.Name}
	project.ParentDB = CreateORMWithCustomDB(ctx, project, drivers.CreatePostgresDBCustom(ctx, "unused"))
	connection := &recorder{}
	project.SetDbConn(connection)
	project.Where("name", "a").Or("name", "b")
	project.Id = 7
	project.Update()
	project.Update()
	project.Delete()

	update := "UPDATE projects SET name = $2, updated_at = $3 WHERE id = $1"
	want := []string{update, update, "DELETE FROM projects WHERE id = $1"}
	for index, query := range connection.queries {
		connection.queries[index] = strings.Join(strings.Fields(query), " ")
	}
	if !slices.Equal(connection.queries, want) {
		t.Fatalf("queries = %q, want %q", connection.queries, want)
	}
}

// ─── bool and time.Time ──────────────────────────────────────────────────────

func TestBoolAndTimeSurviveARoundTrip(t *testing.T) {
	for _, declared := range []string{"done BOOLEAN, due TIMESTAMP", "done INTEGER, due TEXT"} {
		t.Run(declared, func(t *testing.T) {
			pool := setup(t)
			execute(t, pool, `DROP TABLE tasks`)
			execute(t, pool, `CREATE TABLE tasks (id INTEGER PRIMARY KEY, status TEXT, note TEXT, priority INTEGER, score REAL, project_id INTEGER, `+declared+timestamps)
			ctx := context.Background()
			due := time.Date(2026, 12, 28, 13, 14, 15, 123000000, time.FixedZone("", 3600))

			created := Task{}.DB(ctx)
			created.Done, created.Due = true, due
			if _, err := created.Save(); err != nil {
				t.Fatal(err)
			}
			for range 2 { // the second time after an Update that changed nothing
				task := Task{}.DB(ctx).First()
				if !task.Done || !task.Due.Equal(due) {
					t.Fatalf("done = %v, due = %v", task.Done, task.Due)
				}
				if err := task.Update(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

type Unsupported struct {
	ActiveRecord[*Unsupported]
	Priority int32
}

func (_unsupported Unsupported) DB(ctx context.Context) *Unsupported {
	unsupported := &_unsupported
	unsupported.Table = "tasks"
	unsupported.Columns = Columns{"priority": &unsupported.Priority}
	unsupported.ParentDB = CreateORM(ctx, unsupported)
	return unsupported
}

func TestReadingIntoAnUnsupportedTypePanics(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO tasks (priority) VALUES (3)`)
	defer func() {
		if recover() == nil {
			t.Error("want a panic instead of a lost value")
		}
	}()
	Unsupported{}.DB(context.Background()).First()
}

// ─── NULL ────────────────────────────────────────────────────────────────────

const nullCount = `SELECT (status IS NULL) + (note IS NULL) + (priority IS NULL) + (score IS NULL) + (done IS NULL) + (due IS NULL) + (project_id IS NULL) FROM tasks`

func TestNullStaysNullWhenUnchanged(t *testing.T) {
	loaders := map[string]func(ctx context.Context) *Task{
		"First": func(ctx context.Context) *Task { return Task{}.DB(ctx).First() },
		"Get":   func(ctx context.Context) *Task { return Task{}.DB(ctx).Get()[0] },
		"copy":  func(ctx context.Context) *Task { return Task{}.DB(ctx).First().DB(ctx) },
	}
	for name, load := range loaders {
		t.Run(name, func(t *testing.T) {
			pool := setup(t)
			execute(t, pool, `INSERT INTO tasks (status) VALUES (NULL)`)
			task := load(context.Background())
			task.Note = "changed"
			if err := task.Update(); err != nil {
				t.Fatal(err)
			}
			if got := text(t, pool, nullCount); got != "6" {
				t.Fatalf("NULL columns = %s, want 6", got)
			}
			if got := text(t, pool, `SELECT note FROM tasks`); got != "changed" {
				t.Fatalf("note = %s", got)
			}
			// note now has a value, so emptying it is a real change.
			task.Note = ""
			if err := task.Update(); err != nil {
				t.Fatal(err)
			}
			if got := text(t, pool, `SELECT note FROM tasks`); got != "" {
				t.Fatalf("note = %q, want an empty text", got)
			}
		})
	}
}

// ─── Database errors ─────────────────────────────────────────────────────────

func TestErrTellsAFailedQueryFromNoRows(t *testing.T) {
	setup(t)
	ctx := context.Background()

	if err := (Task{}).DB(ctx).First().Err(); err != nil {
		t.Errorf("First without rows: %v", err)
	}
	query := Task{}.DB(ctx)
	if query.Get(); query.Err() != nil {
		t.Errorf("Get without rows: %v", query.Err())
	}

	if err := (Label{}).DB(ctx).First().Err(); err == nil || !strings.Contains(err.Error(), "labels") {
		t.Errorf("First on a missing table: %v", err)
	}
	labels := Label{}.DB(ctx)
	if labels.Get(); labels.Err() == nil {
		t.Error("Get on a missing table: want an error")
	}
	if labels.Paginate(1, 10); labels.Err() == nil {
		t.Error("Paginate on a missing table: want an error")
	}
}

func TestErrIsForgottenByTheNextQuery(t *testing.T) {
	pool := setup(t)
	labels := Label{}.DB(context.Background())
	labels.Get()
	execute(t, pool, `CREATE TABLE labels (id INTEGER PRIMARY KEY, name TEXT`+timestamps)
	if labels.Get(); labels.Err() != nil {
		t.Errorf("Err after a query that worked: %v", labels.Err())
	}
}

func TestErrIncludesFailedRelations(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO projects (name) VALUES ('p')`)
	execute(t, pool, `INSERT INTO tasks (project_id) VALUES (1)`)
	ctx := context.Background()

	check := func(name string, wantError bool, with func(*Task) *Task) {
		t.Helper()
		if err := with(Task{}.DB(ctx)).First().Err(); (err != nil) != wantError {
			t.Errorf("First %s: %v", name, err)
		}
		query := with(Task{}.DB(ctx))
		if query.Get(); (query.Err() != nil) != wantError {
			t.Errorf("Get %s: %v", name, query.Err())
		}
	}
	check("With Project", false, func(task *Task) *Task { return task.With("Project") })
	check("With Comments", true, func(task *Task) *Task { return task.With("Comments") })
	check("With Labels", true, func(task *Task) *Task { return task.With("Labels") })
	check("WithCount Comments", true, func(task *Task) *Task { return task.WithCount("Comments") })

	execute(t, pool, `DROP TABLE projects`)
	check("With missing Project", true, func(task *Task) *Task { return task.With("Project") })
}
