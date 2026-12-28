package rows

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/db/drivers"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

func TestOrAndGroups(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO tasks (project_id, status, priority) VALUES
		(1, 'open', 1), (1, 'open', 5), (1, 'late', 1), (1, 'done', 5),
		(2, 'open', 5), (2, 'late', 5)`)
	ctx := context.Background()

	for name, test := range map[string]struct {
		query func() *Task
		want  []int64
	}{
		"Or stays inside the earlier Where": {func() *Task {
			return Task{}.DB(ctx).Where("project_id", 1).Where("status", "open").Or("status", "late")
		}, []int64{1, 2, 3}},
		"several Or": {func() *Task {
			return Task{}.DB(ctx).Where("project_id", 1).Where("status", "open").Or("status", "late").Or("status", "done")
		}, []int64{1, 2, 3, 4}},
		"Where after Or": {func() *Task {
			return Task{}.DB(ctx).Where("status", "open").Or("status", "late").Where("project_id", 1)
		}, []int64{1, 2, 3}},
		"Or first": {func() *Task {
			return Task{}.DB(ctx).Or("status", "done")
		}, []int64{4}},
		"Or after WhereIn and WhereNull": {func() *Task {
			return Task{}.DB(ctx).Where("project_id", 1).WhereIn("status", []any{"done"}).Or("status", "late").WhereNull("note").Or("note", "x")
		}, []int64{3, 4}},
		"WhereGroup": {func() *Task {
			return Task{}.DB(ctx).Where("project_id", 1).WhereGroup(func(query *Task) {
				query.WhereGroup(func(query *Task) {
					query.Where("status", "open").Where("priority", ">", 3)
				}).Or("status", "late")
			})
		}, []int64{2, 3}},
		"OrGroup": {func() *Task {
			return Task{}.DB(ctx).Where("project_id", 1).Where("status", "late").OrGroup(func(query *Task) {
				query.Where("status", "open").Where("priority", ">", 3)
			})
		}, []int64{2, 3}},
		"Or first in a group": {func() *Task {
			return Task{}.DB(ctx).Where("project_id", 1).WhereGroup(func(query *Task) {
				query.Or("status", "late").Or("status", "done")
			})
		}, []int64{3, 4}},
		"empty groups": {func() *Task {
			return Task{}.DB(ctx).WhereGroup(func(*Task) {}).Where("project_id", 2).OrGroup(func(*Task) {})
		}, []int64{5, 6}},
	} {
		t.Run(name, func(t *testing.T) {
			list := test.query().OrderBy("id")
			var ids []int64
			for _, task := range list.Get() {
				ids = append(ids, task.Id)
			}
			if list.Err() != nil || !slices.Equal(ids, test.want) {
				t.Errorf("ids = %v (%v), want %v", ids, list.Err(), test.want)
			}
			if count, err := test.query().Count(); err != nil || count != int64(len(test.want)) {
				t.Errorf("count = %d (%v), want %d", count, err, len(test.want))
			}
		})
	}
}

func TestDeleteWithOrStaysInsideTheEarlierWhere(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO tasks (project_id, status) VALUES (1, 'open'), (1, 'late'), (2, 'late')`)
	if err := (Task{}).DB(context.Background()).Where("project_id", 1).Where("status", "open").Or("status", "late").Delete(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, `SELECT group_concat(project_id) FROM tasks`); got != "2" {
		t.Errorf("projects left = %s, want 2", got)
	}
}

// The filter on a relation's rows must not be an alternative to the parent's id.
func TestOrOnARelationStaysWithItsParent(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO projects (name) VALUES ('a'), ('b')`)
	execute(t, pool, `INSERT INTO tasks (project_id, status) VALUES (1, 'open'), (1, 'done'), (2, 'late')`)
	project := Project{}.DB(context.Background()).First()
	tasks := project.HasMany(Task{}.DB(project.GetCtx()).Where("status", "open").Or("status", "late"))
	tasks.Load()
	if tasks.Err() != nil {
		t.Fatal(tasks.Err())
	}
	if got := tasks.Items(); len(got) != 1 || got[0].Status != "open" {
		t.Errorf("tasks = %d, want the project's own open task", len(got))
	}
}

func TestPostgresGroups(t *testing.T) {
	driver := drivers.CreatePostgresDBCustom(context.Background(), "unused").Driver
	driver.SetTable("tasks")
	driver.Where_("a", []any{1})
	driver.BeginGroup_()
	driver.Where_("b", []any{">", 2}).Where_("c", []any{3})
	driver.EndGroup_(false)
	driver.Or_("d", 4).WhereIn_("e", []any{5, 6})
	connection := &recorder{}
	var executor DBTX = connection
	if err := driver.Update_(executor, []string{"f"}, []any{7}); err != nil {
		t.Fatal(err)
	}
	want := "UPDATE tasks SET f = $7 WHERE a = $1 AND ((b > $2 AND c = $3) OR d = $4) AND e IN ($5, $6)"
	if got := strings.Join(strings.Fields(connection.queries[0]), " "); got != want {
		t.Errorf("query = %s, want %s", got, want)
	}
}
