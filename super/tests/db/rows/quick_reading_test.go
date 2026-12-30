package rows

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	. "github.com/nicklasjeppesen/going_internal/super/db"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

// A query is read another way from the second time on, when it was quick. The
// answer must be the same, with a context that can be cancelled and without.
func TestTheSameRowsEveryTime(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO projects (id, name, created_at, updated_at) VALUES
		(1, 'text', '2026-01-02 03:04:05', '2026-01-02 03:04:05.123456789+00:00'),
		(2, 'zone', '2026-01-02 03:04:05+02:00', '2026-01-02T03:04:05Z'),
		(3, 'null', NULL, NULL)`)
	cancellable, cancel := context.WithCancel(context.Background())
	defer cancel()
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	want := map[string][2]time.Time{
		"text": {base, base.Add(123456789)}, "zone": {base.Add(-2 * time.Hour), base}, "null": {},
	}

	for _, ctx := range []context.Context{context.Background(), cancellable} {
		for round := range 3 {
			projects := Project{}.DB(ctx).Where("id", ">", 0).OrderBy("created_at").Get()
			if len(projects) != 3 {
				t.Fatalf("round %d: %d rows", round, len(projects))
			}
			projects = append(projects, Project{}.DB(ctx).Where("id", 1).First())
			for _, project := range projects {
				times := want[project.Name]
				if !project.Created_at.Equal(times[0]) || !project.Updated_at.Equal(times[1]) {
					t.Errorf("round %d: %s has %v and %v, want %v", round, project.Name, project.Created_at, project.Updated_at, times)
				}
			}
		}
	}
}

// Times stored as numbers can't be read as text, so the driver reads them.
func TestTimesStoredAsNumbers(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO projects (id, name, created_at, updated_at) VALUES (1, 'number', 1767323045, 1767323045)`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	want := time.Unix(1767323045, 0)
	for range 3 {
		if project := (Project{}).DB(ctx).OrderBy("id").First(); !project.Created_at.Equal(want) {
			t.Errorf("First: %v, want %v", project.Created_at, want)
		}
		if projects := (Project{}).DB(ctx).OrderBy("id").Get(); len(projects) != 1 || !projects[0].Updated_at.Equal(want) {
			t.Errorf("Get: %v", projects)
		}
	}
}

func TestQuickQueriesTakeArguments(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO projects (id, name) VALUES (1, 'a'), (2, 'b'), (3, 'c')`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, name := range []string{"a", "b", "c", "a"} {
		if project := (Project{}).DB(ctx).Where("name", name).First(); project.Name != name {
			t.Errorf("First: %q, want %q", project.Name, name)
		}
		projects := Project{}.DB(ctx).WhereIn("name", []any{name}).Get()
		if len(projects) != 1 || projects[0].Name != name {
			t.Errorf("Get: %d rows for %q", len(projects), name)
		}
	}
}

func TestACancelledRequestReadsNothing(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `INSERT INTO projects (id, name) VALUES (1, 'a')`)
	ctx, cancel := context.WithCancel(context.Background())
	for range 2 { // so the query is known to be quick
		if projects := (Project{}).DB(ctx).OrderBy("id").Get(); len(projects) != 1 {
			t.Fatalf("%d rows", len(projects))
		}
	}
	cancel()
	query := Project{}.DB(ctx).OrderBy("id")
	if projects := query.Get(); len(projects) != 0 || !errors.Is(query.Err(), context.Canceled) {
		t.Errorf("%d rows and %v, want none and context.Canceled", len(projects), query.Err())
	}
	if name := (Project{}).DB(context.Background()).OrderBy("id").First().Name; name != "a" {
		t.Errorf("the next query read %q", name)
	}
}

// Endless reads a view that takes minutes to give its first row.
type Endless struct {
	ActiveRecord[*Endless]
	Total int64
}

func (_endless Endless) DB(ctx context.Context) *Endless {
	endless := &_endless
	endless.Table = "endless"
	endless.Columns = Columns{"total": &endless.Total}
	endless.ParentDB = CreateORM(ctx, endless)
	return endless
}

func TestALongQueryIsStopped(t *testing.T) {
	pool := setup(t)
	execute(t, pool, `CREATE VIEW endless AS SELECT 1 AS id, NULL AS created_at, NULL AS updated_at, (
		WITH RECURSIVE numbers(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM numbers WHERE n < 3000000000)
		SELECT count(*) FROM numbers) AS total`)
	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		query, started := Endless{}.DB(ctx), time.Now()
		query.Get()
		if took := time.Since(started); took > 5*time.Second || query.Err() == nil {
			t.Errorf("took %v, error %v", took, query.Err())
		}
		cancel()
	}
}

// Requests that come and go while others read and write.
func TestReadingWhileRequestsAreCancelled(t *testing.T) {
	pool := setup(t)
	for id := range 200 {
		execute(t, pool, `INSERT INTO projects (id, name) VALUES (?, ?)`, id+1, fmt.Sprint("project ", id+1))
	}
	var wait sync.WaitGroup
	for worker := range 24 {
		wait.Go(func() {
			for round := range 150 {
				ctx, cancel := context.WithCancel(context.Background())
				if (worker+round)%3 == 0 {
					go cancel()
				}
				query := Project{}.DB(ctx).OrderBy("id").Limit(50 + round%5)
				projects := query.Get()
				if err := query.Err(); err != nil && !errors.Is(err, context.Canceled) && ctx.Err() == nil {
					t.Errorf("reading: %v", err)
				}
				for index, project := range projects {
					if project.Id != int64(index+1) || project.Name != fmt.Sprint("project ", index+1) {
						t.Errorf("row %d is %d %q", index, project.Id, project.Name)
					}
				}
				if worker == 0 {
					project := Project{}.DB(context.Background()).Where("id", 200).First()
					project.Name = "project 200"
					if err := project.Update(); err != nil {
						t.Errorf("writing: %v", err)
					}
				}
				cancel()
			}
		})
	}
	wait.Wait()
}

// Wide has more columns than there are bits in a number.
type Wide struct {
	ActiveRecord[*Wide]
	Numbers [70]int64
}

func (_wide Wide) DB(ctx context.Context) *Wide {
	wide := &_wide
	wide.Table = "wide"
	wide.Columns = Columns{}
	for index := range wide.Numbers {
		wide.Columns[fmt.Sprint("c", index)] = &wide.Numbers[index]
	}
	wide.ParentDB = CreateORM(ctx, wide)
	return wide
}

// Update writes the columns that were changed and leaves the others, whichever
// they are.
func TestUpdateOfAWideRow(t *testing.T) {
	pool := setup(t)
	columns := ""
	for index := range 70 {
		columns += fmt.Sprint(", c", index, " INTEGER DEFAULT 1")
	}
	execute(t, pool, `CREATE TABLE wide (id INTEGER PRIMARY KEY, created_at TIMESTAMP, updated_at TIMESTAMP`+columns+`)`)
	execute(t, pool, `INSERT INTO wide (id) VALUES (1)`)
	for changed := range 70 {
		wide := Wide{}.DB(context.Background()).OrderBy("id").Get()[0]
		other := (changed + 1) % 70
		execute(t, pool, fmt.Sprint(`UPDATE wide SET c`, other, ` = 500`)) // by someone else, after the row was read
		wide.Numbers[changed] = 100
		if err := wide.Update(); err != nil {
			t.Fatal(err)
		}
		if got := text(t, pool, fmt.Sprint(`SELECT c`, changed, ` || ' ' || c`, other, ` FROM wide`)); got != "100 500" {
			t.Errorf("columns %d and %d are %s, want 100 500", changed, other, got)
		}
	}
}
