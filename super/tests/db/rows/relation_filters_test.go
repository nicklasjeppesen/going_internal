package rows

import (
	"context"
	"testing"
)

func TestHasOneWithFilters(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO projects (name) VALUES ('first'), ('second'), ('none')`)
	execute(t, pool, `INSERT INTO tasks (project_id, status, priority) VALUES (1, 'open', 9), (1, 'late', 1), (1, 'late', 5), (2, 'late', 2), (2, 'late', 1), (3, 'open', 1)`)
	ctx := context.Background()

	if got := (Project{}).DB(ctx).Where("id", 1).With("LateTask").First().LateTask().Item().Priority; got != 5 {
		t.Errorf("First: priority = %d, want 5", got)
	}
	projects := Project{}.DB(ctx).With("LateTask").OrderBy("id").Get()
	for index, want := range []int64{5, 2, 0} { // the third project has no late task
		if got := projects[index].LateTask().Item().Priority; got != want {
			t.Errorf("Get: project %d: priority = %d, want %d", index+1, got, want)
		}
	}
}

func TestWherePivotInKeepsTheOtherFilters(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `CREATE TABLE labels (id INTEGER PRIMARY KEY, name TEXT`+timestamps)
	execute(t, pool, `CREATE TABLE label_project (project_id INTEGER, label_id INTEGER, visible INTEGER, colour TEXT, size TEXT)`)
	execute(t, pool, `INSERT INTO projects (name) VALUES ('p')`)
	execute(t, pool, `INSERT INTO labels (name) VALUES ('match'), ('hidden'), ('green'), ('medium')`)
	execute(t, pool, `INSERT INTO label_project VALUES (1, 1, 1, 'red', 'small'), (1, 2, 0, 'red', 'small'), (1, 3, 1, 'green', 'small'), (1, 4, 1, 'blue', 'medium')`)

	query := Project{}.DB(context.Background()).With("Stickers").WithCount("Stickers")
	project := query.First()
	if query.Err() != nil {
		t.Fatal(query.Err())
	}
	if labels := project.Stickers().Items(); len(labels) != 1 || labels[0].Name != "match" {
		t.Errorf("labels = %d, want only match", len(labels))
	}
	if got := project.RelationCount("Stickers"); got != 1 {
		t.Errorf("count = %d, want 1", got)
	}
}
