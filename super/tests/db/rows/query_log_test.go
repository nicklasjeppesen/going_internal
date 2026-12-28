package rows

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

// Every statement a model sends is timed, and its values are never logged.
func TestQueriesAreLogged(t *testing.T) {
	setup(t)
	ctx := context.Background()
	var logged bytes.Buffer
	before := slog.Default()
	defer slog.SetDefault(before)
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))

	task := Task{}.DB(ctx)
	task.Status = "secret"
	if _, err := task.Save(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		want string // a part of the statement; the order of the columns varies
		run  func()
	}{
		{"LIMIT 1", func() { Task{}.DB(ctx).Where("status", "secret").First() }},
		{"SELECT COUNT(*)", func() { Task{}.DB(ctx).Where("status", "secret").Count() }},
		{"SELECT EXISTS", func() { Task{}.DB(ctx).Where("status", "secret").Exists() }},
		{"GROUP BY status", func() { Task{}.DB(ctx).CountBy("status") }},
		{"FROM tasks", func() { Task{}.DB(ctx).Get() }},
		{"UPDATE tasks", func() { task.Note = "secret"; task.Update() }},
		{"DELETE FROM tasks", func() { task.Delete() }},
	} {
		logged.Reset()
		test.run()
		if got := logged.String(); strings.Count(got, "msg=query") != 1 || !strings.Contains(got, test.want) || strings.Contains(got, "secret") {
			t.Errorf("%s: logged = %s", test.want, got)
		}
	}
}
