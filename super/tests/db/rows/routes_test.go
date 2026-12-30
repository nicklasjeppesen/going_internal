package rows

import (
	"bytes"
	"context"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	. "github.com/nicklasjeppesen/going_internal/super/db"
	"github.com/nicklasjeppesen/going_internal/super/route"
)

// taskRoutes registers routes for the tasks, of which one needs a value that a
// task doesn't have.
func taskRoutes(t *testing.T) {
	t.Helper()
	route.Reset()
	t.Cleanup(route.Reset)
	for name, path := range map[string]string{
		"tasks.front":    "/{$}",
		"tasks.index":    "/tasks",
		"tasks.show":     "/tasks/{id}",
		"tasks.project":  "/projects/{project_id}/tasks/{id}",
		"tasks.file":     "/files/{note...}",
		"tasks.group":    "/groups/{groupId}/tasks/{id}",
		"projects.index": "/projects",
	} {
		if err := route.Register(name, "GET", path); err != nil {
			t.Fatal(err)
		}
	}
}

// One route without a value for a placeholder took a random number of the other
// links with it, so this asks more than once.
func TestAddRoutesOnlySkipsTheRouteThatLacksAValue(t *testing.T) {
	pool := setup(t)
	taskRoutes(t)
	execute(t, pool, `INSERT INTO tasks (status, note, project_id) VALUES ('open', 'notes/a b.txt', 7), ('late', 'plan.txt', 8)`)
	first := map[string]string{
		"tasks.front":   "/",
		"tasks.index":   "/tasks",
		"tasks.show":    "/tasks/1",
		"tasks.project": "/projects/7/tasks/1",
		"tasks.file":    "/files/notes/a%20b.txt",
	}
	second := map[string]string{
		"tasks.front":   "/",
		"tasks.index":   "/tasks",
		"tasks.show":    "/tasks/2",
		"tasks.project": "/projects/8/tasks/2",
		"tasks.file":    "/files/plan.txt",
	}
	for range 30 {
		tasks := Task{}.DB(context.Background()).OrderBy("id").AddRoutes("tasks").Get()
		if len(tasks) != 2 || !reflect.DeepEqual(tasks[0].Routes, first) || !reflect.DeepEqual(tasks[1].Routes, second) {
			t.Fatalf("Get: got %v and %v", tasks[0].Routes, tasks[1].Routes)
		}
		if task := (Task{}).DB(context.Background()).Where("id", 2).AddRoutes("tasks").First(); !reflect.DeepEqual(task.Routes, second) {
			t.Fatalf("First: got %v", task.Routes)
		}
	}
}

// A value that isn't in the model is given in the call.
func TestAddRoutesWithAValueFromTheCall(t *testing.T) {
	threeTasks(t)
	taskRoutes(t)
	task := Task{}.DB(context.Background()).Where("id", 3).AddRoutes("tasks", Responsehandler{"groupId": "4"}).First()
	if got := task.Routes["tasks.group"]; got != "/groups/4/tasks/3" {
		t.Errorf("got %q in %v", got, task.Routes)
	}
}

// The log says which route has no link and why, once and not for every row.
func TestAddRoutesLogsTheRouteWithoutALink(t *testing.T) {
	threeTasks(t)
	taskRoutes(t)
	var logged bytes.Buffer
	before := slog.Default()
	defer slog.SetDefault(before)
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))

	Task{}.DB(context.Background()).AddRoutes("tasks.group").Get()
	if got := logged.String(); strings.Count(got, "level=WARN") != 1 || !strings.Contains(got, "route=tasks.group rows=3") || !strings.Contains(got, "missing [groupId]") {
		t.Errorf("logged %s", got)
	}
}
