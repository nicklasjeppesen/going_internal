package rows

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	. "github.com/nicklasjeppesen/going_internal/super/db"
	relations "github.com/nicklasjeppesen/going_internal/super/db/relationship"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

var errRefused = errors.New("refused")

// Article has all four callbacks. They write their name in Calls, and the one
// named in Refuse returns errRefused.
type Article struct {
	ActiveRecord[*Article]
	Title     string
	Slug      string
	Status    Status
	ProjectId int64

	Calls  []string
	Refuse string
	During func(ctx context.Context) error // runs in BeforeSave and BeforeDelete
}

func (_article Article) DB(ctx context.Context) *Article {
	article := &_article
	article.Table = "articles"
	article.Columns = Columns{
		"title":      &article.Title,
		"slug":       &article.Slug,
		"status":     Enum(&article.Status, StatusLead, StatusActive),
		"project_id": &article.ProjectId,
	}
	article.ParentDB = CreateORM(ctx, article)
	return article
}

func (article *Article) called(name string) error {
	article.Calls = append(article.Calls, name)
	if article.Refuse == name {
		return errRefused
	}
	return nil
}

func (article *Article) BeforeSave(ctx context.Context) error {
	article.Title = strings.TrimSpace(article.Title)
	if article.During != nil {
		if err := article.During(ctx); err != nil {
			return err
		}
	}
	return article.called("BeforeSave")
}

func (article *Article) BeforeCreate(context.Context) error {
	article.Slug = strings.ToLower(article.Title) // BeforeSave has trimmed it
	if article.Status == "" {
		article.Status = StatusLead
	}
	return article.called("BeforeCreate")
}

func (article *Article) BeforeUpdate(context.Context) error {
	return article.called("BeforeUpdate")
}

func (article *Article) BeforeDelete(ctx context.Context) error {
	if article.During != nil {
		if err := article.During(ctx); err != nil {
			return err
		}
	}
	return article.called("BeforeDelete")
}

func (project *Project) Articles() *relations.HasManyRelation[*Article] {
	return project.HasMany(Article{}.DB(project.GetCtx()))
}

const articlesTable = `CREATE TABLE articles (id INTEGER PRIMARY KEY, title TEXT, slug TEXT, status TEXT, project_id INTEGER` + timestamps

const articles = `SELECT coalesce(group_concat(title || '/' || slug || '/' || status, ','), '') FROM articles`

func TestCallbacksRunInOrderAndTheirChangesAreWritten(t *testing.T) {
	pool := setup(t)
	execute(t, pool, articlesTable)
	ctx := context.Background()

	article := Article{}.DB(ctx)
	article.Title = "  Hello "
	saved, err := article.Save()
	if err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, articles); got != "Hello/hello/lead" {
		t.Errorf("after Save: %s", got)
	}
	saved.Title = " Bye "
	if err := saved.Update(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, articles); got != "Bye/hello/lead" {
		t.Errorf("after Update: %s", got)
	}
	if err := saved.Delete(); err != nil {
		t.Fatal(err)
	}
	want := []string{"BeforeSave", "BeforeCreate", "BeforeSave", "BeforeUpdate", "BeforeDelete"}
	if !slices.Equal(saved.Calls, want) {
		t.Errorf("calls = %v, want %v", saved.Calls, want)
	}
	if got := text(t, pool, articles); got != "" {
		t.Errorf("after Delete: %s", got)
	}
}

func TestCallbackErrorStopsTheWrite(t *testing.T) {
	for name, test := range map[string]struct {
		write func(article *Article) error
		calls []string
	}{
		"BeforeSave":   {func(article *Article) error { return article.Update() }, []string{"BeforeSave"}},
		"BeforeCreate": {func(article *Article) error { _, err := article.Save(); return err }, []string{"BeforeSave", "BeforeCreate"}},
		"BeforeUpdate": {func(article *Article) error { return article.Update() }, []string{"BeforeSave", "BeforeUpdate"}},
		"BeforeDelete": {func(article *Article) error { return article.Delete() }, []string{"BeforeDelete"}},
	} {
		t.Run(name, func(t *testing.T) {
			pool := setup(t)
			execute(t, pool, articlesTable)
			execute(t, pool, `INSERT INTO articles (title, slug, status) VALUES ('a', 'a', 'lead')`)
			article := Article{}.DB(context.Background()).First()
			article.Title, article.Refuse = "changed", name
			err := test.write(article)
			if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), name) {
				t.Errorf("error = %v", err)
			}
			if !slices.Equal(article.Calls, test.calls) {
				t.Errorf("calls = %v, want %v", article.Calls, test.calls)
			}
			if got := text(t, pool, articles); got != "a/a/lead" {
				t.Errorf("rows = %s", got)
			}
		})
	}
}

func TestDeleteOnAQueryRunsNoCallbacks(t *testing.T) {
	pool := setup(t)
	execute(t, pool, articlesTable)
	execute(t, pool, `INSERT INTO articles (title, slug, status) VALUES ('a', 'a', 'lead'), ('b', 'b', 'lead')`)
	query := Article{}.DB(context.Background()).Where("title", "a")
	query.Refuse = "BeforeDelete"
	if err := query.Delete(); err != nil || len(query.Calls) != 0 {
		t.Errorf("error = %v, calls = %v", err, query.Calls)
	}
	if got := text(t, pool, articles); got != "b/b/lead" {
		t.Errorf("rows = %s", got)
	}
}

func TestCallbacksRunWhenSavedThroughARelation(t *testing.T) {
	pool := setup(t)
	execute(t, pool, articlesTable)
	execute(t, pool, `INSERT INTO projects (name) VALUES ('p')`)
	ctx := context.Background()
	article := Article{}.DB(ctx)
	article.Title = " Hello"
	if err := (Project{}).DB(ctx).First().Articles().Save(article); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, `SELECT slug || project_id FROM articles`); got != "hello1" {
		t.Errorf("row = %s", got)
	}
}

func TestCallbacksJoinTheTransaction(t *testing.T) {
	pool := setup(t)
	execute(t, pool, articlesTable)
	err := Transaction(context.Background(), func(ctx context.Context) error {
		article := Article{}.DB(ctx)
		article.Title = "a"
		article.During = func(ctx context.Context) error {
			project := Project{}.DB(ctx)
			project.Name = "made in the callback"
			_, err := project.Save()
			return err
		}
		if _, err := article.Save(); err != nil {
			t.Errorf("Save: %v", err)
		}
		return errRefused // roll back
	})
	if !errors.Is(err, errRefused) {
		t.Fatal(err)
	}
	if got := text(t, pool, `SELECT (SELECT count(*) FROM articles) + (SELECT count(*) FROM projects)`); got != "0" {
		t.Errorf("rows = %s, want 0", got)
	}
}

func TestCallbackCantWriteItsOwnModel(t *testing.T) {
	pool := setup(t)
	execute(t, pool, articlesTable)
	execute(t, pool, `INSERT INTO articles (title, slug, status) VALUES ('a', 'a', 'lead')`)
	article := Article{}.DB(context.Background()).First()
	article.During = func(context.Context) error { return article.Update() }
	if err := article.Update(); err == nil {
		t.Error("Update in BeforeSave: want an error")
	}
	if err := article.Delete(); err == nil {
		t.Error("Update in BeforeDelete: want an error")
	}
	article.During = nil
	if err := article.Update(); err != nil {
		t.Errorf("Update afterwards: %v", err)
	}
}

type WrongCallback struct {
	ActiveRecord[*WrongCallback]
	Name string
}

func (_wrong WrongCallback) DB(ctx context.Context) *WrongCallback {
	wrong := &_wrong
	wrong.Table = "projects"
	wrong.Columns = Columns{"name": &wrong.Name}
	wrong.ParentDB = CreateORM(ctx, wrong)
	return wrong
}

func (wrong *WrongCallback) BeforeSave() error { return nil } // no context

func TestCallbackWithAnotherSignatureIsAnError(t *testing.T) {
	setup(t)
	_, err := WrongCallback{}.DB(context.Background()).Save()
	if err == nil || !strings.Contains(err.Error(), "WrongCallback.BeforeSave must be a func(context.Context) error") {
		t.Errorf("error = %v", err)
	}
}
