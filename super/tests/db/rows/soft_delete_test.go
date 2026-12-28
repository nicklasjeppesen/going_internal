package rows

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	. "github.com/nicklasjeppesen/going_internal/super/db"
	relations "github.com/nicklasjeppesen/going_internal/super/db/relationship"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

type Note struct {
	ActiveRecord[*Note]
	Text      string
	ProjectId int64
	DeletedAt *time.Time
	Refuse    bool
}

func (_note Note) DB(ctx context.Context) *Note {
	note := &_note
	note.Table = "notes"
	note.Columns = Columns{
		"text":       &note.Text,
		"project_id": &note.ProjectId,
		"deleted_at": SoftDelete(&note.DeletedAt),
	}
	note.ParentDB = CreateORM(ctx, note)
	return note
}

func (note *Note) BeforeDelete(context.Context) error {
	if note.Refuse {
		return errRefused
	}
	return nil
}

func (project *Project) Notes() *relations.HasManyRelation[*Note] {
	return project.HasMany(Note{}.DB(project.GetCtx()))
}

func (project *Project) AllNotes() *relations.HasManyRelation[*Note] {
	return project.HasMany(Note{}.DB(project.GetCtx()).WithDeleted())
}

func (project *Project) TaggedNotes() *relations.BelongsToManyRelation[*Note] {
	return project.BelongsToMany(Note{}.DB(project.GetCtx()))
}

// Reply belongs to a note.
type Reply struct {
	ActiveRecord[*Reply]
	NoteId int64
}

func (_reply Reply) DB(ctx context.Context) *Reply {
	reply := &_reply
	reply.Table = "replies"
	reply.Columns = Columns{"note_id": &reply.NoteId}
	reply.ParentDB = CreateORM(ctx, reply)
	return reply
}

func (reply *Reply) Note() *relations.BelongsTo[*Note] {
	return reply.BelongsTo(Note{}.DB(reply.GetCtx()))
}

func (reply *Reply) AnyNote() *relations.BelongsTo[*Note] {
	return reply.BelongsTo(Note{}.DB(reply.GetCtx()).WithDeleted())
}

const remaining = `SELECT coalesce(group_concat(id), '') FROM (SELECT id FROM notes WHERE deleted_at IS NULL ORDER BY id)`

// setupNotes makes four notes, the last one deleted.
func setupNotes(t *testing.T) *sql.DB {
	pool := setup(t)
	execute(t, pool, `CREATE TABLE notes (id INTEGER PRIMARY KEY, text TEXT, project_id INTEGER, deleted_at TIMESTAMP`+timestamps)
	execute(t, pool, `CREATE TABLE replies (id INTEGER PRIMARY KEY, note_id INTEGER`+timestamps)
	execute(t, pool, `CREATE TABLE note_project (project_id INTEGER, note_id INTEGER)`)
	execute(t, pool, `INSERT INTO projects (name) VALUES ('p')`)
	execute(t, pool, `INSERT INTO notes (text, project_id, deleted_at) VALUES ('a', 1, NULL), ('b', 1, NULL), ('a', 2, NULL), ('a', 1, '2026-01-02 03:04:05')`)
	execute(t, pool, `INSERT INTO replies (note_id) VALUES (1), (4)`)
	execute(t, pool, `INSERT INTO note_project VALUES (1, 1), (1, 4)`)
	return pool
}

func TestQueriesLeaveOutDeletedRows(t *testing.T) {
	setupNotes(t)
	ctx := context.Background()
	for name, test := range map[string]struct {
		query func() *Note
		want  int
	}{
		"plain":       {func() *Note { return Note{}.DB(ctx) }, 3},
		"Where":       {func() *Note { return Note{}.DB(ctx).Where("text", "a") }, 2},
		"Or":          {func() *Note { return Note{}.DB(ctx).Where("id", 1).Or("id", 4) }, 1},
		"WithDeleted": {func() *Note { return Note{}.DB(ctx).WithDeleted().Where("text", "a") }, 3},
		"OnlyDeleted": {func() *Note { return Note{}.DB(ctx).Where("text", "a").OnlyDeleted() }, 1},
	} {
		query := test.query()
		if rows := query.Get(); query.Err() != nil || len(rows) != test.want {
			t.Errorf("%s: Get: %d rows (%v), want %d", name, len(rows), query.Err(), test.want)
		}
		if count, err := test.query().Count(); err != nil || count != int64(test.want) {
			t.Errorf("%s: Count: %d (%v), want %d", name, count, err, test.want)
		}
		if page := test.query().Paginate(1, 10); len(page.Items) != test.want {
			t.Errorf("%s: Paginate: %d", name, len(page.Items))
		}
		counts, err := test.query().CountBy("deleted_at")
		if total := counts[nil]; err != nil || (name != "WithDeleted" && name != "OnlyDeleted" && total != int64(test.want)) {
			t.Errorf("%s: CountBy: %v (%v)", name, counts, err)
		}
	}
	if (Note{}).DB(ctx).Where("id", 4).First().Any() {
		t.Error("First found a deleted row")
	}
	if found, err := (Note{}).DB(ctx).Where("id", 4).Exists(); err != nil || found {
		t.Errorf("Exists = %v (%v)", found, err)
	}
	if deleted := (Note{}).DB(ctx).OnlyDeleted().First(); deleted.Id != 4 || deleted.DeletedAt == nil {
		t.Errorf("deleted row = %d, %v", deleted.Id, deleted.DeletedAt)
	}
}

func TestDeleteRestoreAndForceDelete(t *testing.T) {
	pool := setupNotes(t)
	ctx := context.Background()
	note := Note{}.DB(ctx).First()
	if err := note.Delete(); err != nil || note.DeletedAt == nil {
		t.Fatalf("deleted at %v, %v", note.DeletedAt, err)
	}
	if got := text(t, pool, remaining); got != "2,3" {
		t.Errorf("remaining = %s, want 2,3", got)
	}
	note.Text = "changed" // a deleted row can still be written
	update(t, note)
	if err := note.Restore(); err != nil || note.DeletedAt != nil {
		t.Fatalf("restored: deleted at %v, %v", note.DeletedAt, err)
	}
	update(t, note)
	if got := text(t, pool, remaining); got != "1,2,3" {
		t.Errorf("remaining = %s, want 1,2,3", got)
	}
	if err := note.ForceDelete(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, `SELECT count(*) FROM notes`); got != "3" {
		t.Errorf("rows = %s, want 3", got)
	}
	if err := note.Restore(); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("Restore of a row that is gone: %v", err)
	}
}

func TestDeletingADeletedRowKeepsItsTime(t *testing.T) {
	pool := setupNotes(t)
	if err := (Note{}).DB(context.Background()).OnlyDeleted().First().Delete(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, `SELECT strftime('%Y-%m-%d', deleted_at) FROM notes WHERE id = 4`); got != "2026-01-02" {
		t.Errorf("deleted_at = %s", got)
	}
}

func TestDeleteOnAQueryOnlyMarksTheRows(t *testing.T) {
	pool := setupNotes(t)
	ctx := context.Background()
	if err := (Note{}).DB(ctx).Where("project_id", 1).OrderByDesc("id").Limit(1).Delete(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, remaining); got != "1,3" {
		t.Errorf("with Limit: remaining = %s, want 1,3", got)
	}
	if err := (Note{}).DB(ctx).Where("project_id", 1).Delete(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, remaining); got != "3" {
		t.Errorf("remaining = %s, want 3", got)
	}
	if err := (Note{}).DB(ctx).Where("id", 99).Delete(); err != nil {
		t.Errorf("nothing to delete: %v", err)
	}
	if err := (Note{}).DB(ctx).Where("id", "<", 3).Restore(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, remaining); got != "1,2,3" {
		t.Errorf("after Restore: remaining = %s, want 1,2,3", got)
	}
	if err := (Note{}).DB(ctx).OnlyDeleted().ForceDelete(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, `SELECT count(*) FROM notes`); got != "3" {
		t.Errorf("rows = %s, want 3", got)
	}
	if err := (Note{}).DB(ctx).Where("1=1 OR id", 1).Delete(); err == nil {
		t.Error("a condition that isn't one: want an error")
	}
	if got := text(t, pool, remaining); got != "1,2,3" {
		t.Errorf("remaining = %s, want 1,2,3", got)
	}
}

func TestSoftDeleteRunsTheCallbackAndJoinsTheTransaction(t *testing.T) {
	pool := setupNotes(t)
	ctx := context.Background()
	note := Note{}.DB(ctx).First()
	note.Refuse = true
	if err := note.Delete(); !errors.Is(err, errRefused) {
		t.Errorf("Delete: %v", err)
	}
	Transaction(ctx, func(ctx context.Context) error {
		if err := (Note{}).DB(ctx).First().Delete(); err != nil {
			t.Error(err)
		}
		return context.Canceled // roll back
	})
	if got := text(t, pool, remaining); got != "1,2,3" {
		t.Errorf("remaining = %s, want 1,2,3", got)
	}
}

func TestRelationsLeaveOutDeletedRows(t *testing.T) {
	setupNotes(t)
	ctx := context.Background()
	names := []string{"Notes", "AllNotes", "TaggedNotes"}
	first := Project{}.DB(ctx).With(names...).WithCount(names...).First()
	listed := Project{}.DB(ctx).With(names...).WithCount(names...).Get()[0]
	for load, project := range map[string]*Project{"First": first, "Get": listed} {
		if project.Err() != nil {
			t.Fatal(project.Err())
		}
		for index, got := range []int{len(project.Notes().Items()), len(project.AllNotes().Items()), len(project.TaggedNotes().Items())} {
			if want := []int{2, 3, 1}[index]; got != want || project.RelationCount(names[index]) != int64(want) {
				t.Errorf("%s: %s: %d rows, count %d, want %d", load, names[index], got, project.RelationCount(names[index]), want)
			}
		}
	}

	replies := Reply{}.DB(ctx).With("Note", "AnyNote").OrderBy("id").Get()
	if !replies[0].Note().Item().Any() || replies[1].Note().Item().Any() || !replies[1].AnyNote().Item().Any() {
		t.Error("Get: BelongsTo must leave out the deleted note, unless WithDeleted")
	}
	reply := Reply{}.DB(ctx).With("Note", "AnyNote").Where("id", 2).First()
	if reply.Note().Item().Any() || !reply.AnyNote().Item().Any() {
		t.Error("First: BelongsTo must leave out the deleted note, unless WithDeleted")
	}
}

func TestSoftDeleteFunctionsNeedTheColumn(t *testing.T) {
	pool := oneTask(t)
	ctx := context.Background()
	if query := (Task{}).DB(ctx).OnlyDeleted(); query.Get() == nil || query.Err() == nil {
		t.Error("OnlyDeleted: want an error")
	}
	if err := (Task{}).DB(ctx).OnlyDeleted().Delete(); err == nil {
		t.Error("Delete after OnlyDeleted: want an error")
	}
	if err := (Task{}).DB(ctx).First().Restore(); err == nil {
		t.Error("Restore: want an error")
	}
	if got := text(t, pool, `SELECT count(*) FROM tasks`); got != "1" {
		t.Errorf("rows = %s", got)
	}
}
