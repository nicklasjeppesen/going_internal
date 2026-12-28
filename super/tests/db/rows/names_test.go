package rows

import (
	"context"
	"testing"
)

const injection = "id; DROP TABLE tasks --"

func TestColumnsAndOperatorsThatAreNotNamesFail(t *testing.T) {
	pool := threeTasks(t)
	ctx := context.Background()
	for name, query := range map[string]func() *Task{
		"Where":           func() *Task { return Task{}.DB(ctx).Where("1=1 OR id", 1) },
		"operator":        func() *Task { return Task{}.DB(ctx).Where("id", "= 1 OR 1 =", 1) },
		"not an operator": func() *Task { return Task{}.DB(ctx).Where("id", 1, 2) },
		"no value":        func() *Task { return Task{}.DB(ctx).Where("id") },
		"three values":    func() *Task { return Task{}.DB(ctx).Where("id", "=", 1, 2) },
		"Or":              func() *Task { return Task{}.DB(ctx).Where("id", 1).Or("1=1 OR id", 1) },
		"WhereIn":         func() *Task { return Task{}.DB(ctx).WhereIn("id) OR (1=1", []any{1}) },
		"WhereIn empty":   func() *Task { return Task{}.DB(ctx).WhereIn(injection, nil) },
		"WhereNull":       func() *Task { return Task{}.DB(ctx).WhereNull("1=1 OR id") },
		"WhereNotNull":    func() *Task { return Task{}.DB(ctx).WhereNotNull("1=1 OR id") },
		"WhereMorph":      func() *Task { return Task{}.DB(ctx).WhereMorph("1=1 OR x", "a") },
		"in a group": func() *Task {
			return Task{}.DB(ctx).WhereGroup(func(query *Task) { query.Where("1=1 OR id", 1) })
		},
		"OrderBy":     func() *Task { return Task{}.DB(ctx).OrderBy(injection) },
		"OrderByDesc": func() *Task { return Task{}.DB(ctx).OrderByDesc("(SELECT 1)") },
		"direction":   func() *Task { return Task{}.DB(ctx).OrderBy("id DESC") },
		"empty":       func() *Task { return Task{}.DB(ctx).OrderBy("") },
		"open quote":  func() *Task { return Task{}.DB(ctx).OrderBy(`"id`) },
		"new line":    func() *Task { return Task{}.DB(ctx).OrderBy("id\n") },
	} {
		if first := query().First(); first.Err() == nil || first.Any() {
			t.Errorf("%s: First: %v", name, first.Err())
		}
		list := query()
		if rows := list.Get(); list.Err() == nil || len(rows) != 0 {
			t.Errorf("%s: Get: %d rows, %v", name, len(rows), list.Err())
		}
		if _, err := query().Count(); err == nil {
			t.Errorf("%s: Count: want an error", name)
		}
		if _, err := query().Exists(); err == nil {
			t.Errorf("%s: Exists: want an error", name)
		}
		if err := query().Delete(); err == nil {
			t.Errorf("%s: Delete: want an error", name)
		}
	}
	if _, err := (Task{}).DB(ctx).CountBy("status, id"); err == nil {
		t.Error("CountBy: want an error")
	}
	if got := text(t, pool, `SELECT count(*) FROM tasks`); got != "3" {
		t.Errorf("rows = %s, want 3", got)
	}
}

func TestNamesAndOperatorsThatWork(t *testing.T) {
	pool := threeTasks(t)
	execute(t, pool, `ALTER TABLE tasks ADD COLUMN "order" INTEGER DEFAULT 1`)
	execute(t, pool, `ALTER TABLE tasks ADD COLUMN beløb INTEGER DEFAULT 1`)
	ctx := context.Background()
	for name, query := range map[string]*Task{
		"with table": Task{}.DB(ctx).Where("tasks.id", ">", 0).OrderBy("tasks.id"),
		"quoted":     Task{}.DB(ctx).Where(`"order"`, 1).OrderByDesc(`tasks."order"`),
		"Danish":     Task{}.DB(ctx).Where("beløb", 1).OrderBy("beløb"),
		"like":       Task{}.DB(ctx).Where("status", "like", "%"),
		"not like":   Task{}.DB(ctx).Where("status", "NOT  LIKE", "x%"),
		"is":         Task{}.DB(ctx).Where("note", "IS", nil),
		"not equal":  Task{}.DB(ctx).Where("status", "<>", "x"),
	} {
		if rows := query.Get(); query.Err() != nil || len(rows) != 3 {
			t.Errorf("%s: rows = %d (%v), want 3", name, len(rows), query.Err())
		}
	}
}
