package rows

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	. "github.com/nicklasjeppesen/going_internal/super/db"
	"github.com/nicklasjeppesen/going_internal/super/db/drivers"
	relations "github.com/nicklasjeppesen/going_internal/super/db/relationship"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

type Task struct {
	ActiveRecord[*Task]
	Status    string
	Note      string
	Priority  int64
	Score     float64
	Done      bool
	Due       time.Time
	ProjectId int64
}

func (_task Task) DB(ctx context.Context) *Task {
	task := &_task
	task.Table = "tasks"
	task.Columns = Columns{
		"status":     &task.Status,
		"note":       &task.Note,
		"priority":   &task.Priority,
		"score":      &task.Score,
		"done":       &task.Done,
		"due":        &task.Due,
		"project_id": &task.ProjectId,
	}
	task.ParentDB = CreateORM(ctx, task)
	return task
}

func (task *Task) Project() *relations.BelongsTo[*Project] {
	return task.BelongsTo(Project{}.DB(task.GetCtx()))
}

func (task *Task) Labels() *relations.BelongsToManyRelation[*Label] {
	return task.BelongsToMany(Label{}.DB(task.GetCtx()))
}

func (task *Task) Comments() *relations.HasManyRelation[*Comment] {
	return task.HasMany(Comment{}.DB(task.GetCtx()))
}

// OpenTasks and FinishedTasks split the project's tasks on whether due is NULL.
func (project *Project) OpenTasks() *relations.HasManyRelation[*Task] {
	return project.HasMany(Task{}.DB(project.GetCtx())).WhereNull("due")
}

func (project *Project) FinishedTasks() *relations.HasManyRelation[*Task] {
	return project.HasMany(Task{}.DB(project.GetCtx())).WhereNotNull("due")
}

// LateTask is the project's late task with the highest priority.
func (project *Project) LateTask() *relations.HasOneRelation[*Task] {
	return project.HasOne(Task{}.DB(project.GetCtx())).Where("status", "late").OrderByDesc("priority")
}

// Stickers are the project's visible labels in two of the colours.
func (project *Project) Stickers() *relations.BelongsToManyRelation[*Label] {
	return project.BelongsToMany(Label{}.DB(project.GetCtx())).
		WherePivot("visible", 1).
		WherePivotIn("colour", []any{"red", "blue"}).
		WherePivotIn("size", []any{"small", "large"})
}

type Project struct {
	ActiveRecord[*Project]
	Name string
}

func (_project Project) DB(ctx context.Context) *Project {
	project := &_project
	project.Table = "projects"
	project.Columns = Columns{"name": &project.Name}
	project.ParentDB = CreateORM(ctx, project)
	return project
}

type Label struct {
	ActiveRecord[*Label]
	Name string
}

func (_label Label) DB(ctx context.Context) *Label {
	label := &_label
	label.Table = "labels"
	label.Columns = Columns{"name": &label.Name}
	label.ParentDB = CreateORM(ctx, label)
	return label
}

type Comment struct {
	ActiveRecord[*Comment]
	TaskId int64
}

func (_comment Comment) DB(ctx context.Context) *Comment {
	comment := &_comment
	comment.Table = "comments"
	comment.Columns = Columns{"task_id": &comment.TaskId}
	comment.ParentDB = CreateORM(ctx, comment)
	return comment
}

const timestamps = `, created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP, updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP)`

// setup makes an empty database with tasks and projects; the labels and
// comments tables are missing on purpose.
func setup(t *testing.T) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rows.db")
	t.Setenv("DB_CONNECTION", "sqlite")
	t.Setenv("DB_PATH", path)
	t.Cleanup(drivers.ResetPools)
	pool := Pool()
	execute(t, pool, `CREATE TABLE tasks (id INTEGER PRIMARY KEY, status TEXT, note TEXT, priority INTEGER, score REAL, done BOOLEAN, due TIMESTAMP, project_id INTEGER`+timestamps)
	execute(t, pool, `CREATE TABLE projects (id INTEGER PRIMARY KEY, name TEXT`+timestamps)
	return pool
}

func execute(t *testing.T, pool *sql.DB, statement string, arguments ...any) {
	t.Helper()
	if _, err := pool.Exec(statement, arguments...); err != nil {
		t.Fatal(err)
	}
}

func text(t *testing.T, pool *sql.DB, query string) string {
	t.Helper()
	var value sql.NullString
	if err := pool.QueryRow(query).Scan(&value); err != nil {
		t.Fatal(err)
	}
	if !value.Valid {
		return "NULL"
	}
	return value.String
}
