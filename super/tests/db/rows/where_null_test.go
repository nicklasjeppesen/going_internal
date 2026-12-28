package rows

import (
	"context"
	"strings"
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/db/drivers"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

func TestWhereNull(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO tasks (status, note) VALUES ('open', NULL), ('open', ''), ('open', 'x'), ('late', NULL)`)
	ctx := context.Background()

	for name, test := range map[string]struct {
		query *Task
		want  int64
	}{
		"null":               {Task{}.DB(ctx).WhereNull("note"), 2},
		"not null":           {Task{}.DB(ctx).WhereNotNull("note"), 2},
		"after Where":        {Task{}.DB(ctx).Where("status", "open").WhereNull("note"), 1},
		"before Where":       {Task{}.DB(ctx).WhereNotNull("note").Where("status", "open").Where("note", "x"), 1},
		"between parameters": {Task{}.DB(ctx).Where("status", "open").WhereNotNull("note").WhereIn("note", []any{"x", "y"}), 1},
		"with Or":            {Task{}.DB(ctx).WhereNull("note").Or("note", "x"), 3},
		"both":               {Task{}.DB(ctx).WhereNull("note").WhereNotNull("note"), 0},
	} {
		if count, err := test.query.Count(); err != nil || count != test.want {
			t.Errorf("%s: count = %d (%v), want %d", name, count, err, test.want)
		}
		if rows := test.query.Get(); int64(len(rows)) != test.want || test.query.Err() != nil {
			t.Errorf("%s: rows = %d (%v), want %d", name, len(rows), test.query.Err(), test.want)
		}
	}
}

func TestWhereNullOnARelation(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO projects (name) VALUES ('p')`)
	execute(t, pool, `INSERT INTO tasks (project_id, due) VALUES (1, NULL), (1, NULL), (1, '2026-12-28 00:00:00')`)
	ctx := context.Background()

	check := func(project *Project) {
		t.Helper()
		if open, finished := len(project.OpenTasks().Items()), len(project.FinishedTasks().Items()); open != 2 || finished != 1 {
			t.Errorf("open = %d, finished = %d, want 2 and 1", open, finished)
		}
		if open, finished := project.RelationCount("OpenTasks"), project.RelationCount("FinishedTasks"); open != 2 || finished != 1 {
			t.Errorf("counted open = %d, finished = %d, want 2 and 1", open, finished)
		}
	}
	names := []string{"OpenTasks", "FinishedTasks"}
	check(Project{}.DB(ctx).With(names...).WithCount(names...).First())
	check(Project{}.DB(ctx).With(names...).WithCount(names...).Get()[0])
}

// Only the SQL the Postgres driver makes is checked: the parameters around the
// NULL condition must keep their numbers.
func TestPostgresWhereNull(t *testing.T) {
	driver := drivers.CreatePostgresDBCustom(context.Background(), "unused").Driver
	driver.SetTable("tasks")
	driver.Where_("status", []any{"open"}).WhereNull_("due").WhereNotNull_("note")
	connection := &recorder{}
	var executor DBTX = connection
	if err := driver.Delete_(executor, 7); err != nil {
		t.Fatal(err)
	}
	want := "DELETE FROM tasks WHERE status = $1 AND due IS NULL AND note IS NOT NULL AND id = $2"
	if got := strings.Join(strings.Fields(connection.queries[0]), " "); got != want {
		t.Errorf("query = %s, want %s", got, want)
	}
}
