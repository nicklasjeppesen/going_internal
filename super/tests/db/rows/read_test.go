package rows

import (
	"context"
	"sync"
	"testing"
	"time"

	. "github.com/nicklasjeppesen/going_internal/super/db"
)

// Rows from Get make their connection when they need it, statements are used
// again, and values that need no conversion are set directly. None of it may be
// seen from outside.

func TestTimesAreReadAsTheyWereWritten(t *testing.T) {
	pool := setup(t)
	ctx := context.Background()
	due := time.Date(2026, 7, 1, 13, 14, 15, 123456789, time.FixedZone("", 2*60*60))
	task := Task{}.DB(ctx)
	task.Due = due
	if _, err := task.Save(); err != nil {
		t.Fatal(err)
	}
	execute(t, pool, `INSERT INTO tasks (due) VALUES ('2026-07-01 13:14:15'), ('2026-07-01T13:14:15Z'), ('2026-07-01')`)
	want := []time.Time{due, time.Date(2026, 7, 1, 13, 14, 15, 0, time.UTC), time.Date(2026, 7, 1, 13, 14, 15, 0, time.UTC), time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)}
	for index, row := range (Task{}).DB(ctx).OrderBy("id").Get() {
		if !row.Due.Equal(want[index]) {
			t.Errorf("row %d: due = %s, want %s", index, row.Due, want[index])
		}
	}
	if got := text(t, pool, `SELECT CAST(due AS TEXT) FROM tasks WHERE id = 1`); got != "2026-07-01 11:14:15.123456789+00:00" {
		t.Errorf("written as %s", got)
	}
}

func TestRowsFromGetAreModels(t *testing.T) {
	pool := threeTasks(t)
	ctx := context.Background()
	rows := Task{}.DB(ctx).OrderBy("id").Get()
	rows[0].Status = "done"
	if err := rows[0].Update(); err != nil {
		t.Fatal(err)
	}
	if err := rows[1].Delete(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, statuses); got != "done,late" {
		t.Fatalf("statuses = %s", got)
	}
}

func TestRowsFromGetJoinTheTransaction(t *testing.T) {
	pool := threeTasks(t)
	rollback := context.Canceled
	err := Transaction(context.Background(), func(ctx context.Context) error {
		rows := Task{}.DB(ctx).OrderBy("id").Get()
		rows[0].Status = "done"
		if err := rows[0].Update(); err != nil {
			t.Error(err)
		}
		return rollback
	})
	if err != rollback {
		t.Fatal(err)
	}
	if got := text(t, pool, statuses); got != "open,open,late" {
		t.Fatalf("statuses = %s", got)
	}
}

func TestOneRowInParallel(t *testing.T) {
	threeTasks(t)
	row := Task{}.DB(context.Background()).Get()[0]
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			if row.DbConn() == nil || row.GetDriver() != row.DBConnection().Driver {
				t.Error("the row has no connection, or more than one")
			}
		})
	}
	group.Wait()
}

func TestTheTableCanChangeBetweenQueries(t *testing.T) {
	pool := threeTasks(t)
	pool.SetMaxOpenConns(1) // the same connection, with its kept statements
	ctx := context.Background()
	read := func() string { return Task{}.DB(ctx).Where("id", 1).First().Status }
	if got := read(); got != "open" {
		t.Fatalf("status = %q", got)
	}
	execute(t, pool, `ALTER TABLE tasks ADD COLUMN extra TEXT`)
	if got := read(); got != "open" {
		t.Fatalf("after a new column: status = %q", got)
	}
	execute(t, pool, `CREATE TABLE copy (extra TEXT, id INTEGER PRIMARY KEY, project_id INTEGER, due TIMESTAMP, done BOOLEAN, score REAL, priority INTEGER, note TEXT, status TEXT`+timestamps)
	execute(t, pool, `INSERT INTO copy (id, status) VALUES (1, 'copied')`)
	execute(t, pool, `DROP TABLE tasks`)
	execute(t, pool, `ALTER TABLE copy RENAME TO tasks`)
	if got := read(); got != "copied" {
		t.Fatalf("after a new table: status = %q", got)
	}
}
