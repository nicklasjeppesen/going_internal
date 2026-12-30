package migrations

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"
	"github.com/nicklasjeppesen/going_internal/super/db/drivers"
	"github.com/nicklasjeppesen/going_internal/super/db/types"
)

type project struct {
	t        *testing.T
	folder   string
	database *sql.DB
}

func newProject(t *testing.T) *project {
	t.Helper()
	path := filepath.Join(t.TempDir(), "migrations.db")
	t.Setenv("DB_PATH", path)
	database, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return &project{t: t, folder: t.TempDir(), database: database}
}

func (project *project) driver() types.IDrivers {
	return drivers.CreateSQLite(context.Background()).Driver
}

func (project *project) write(filename, content string) {
	project.t.Helper()
	if err := os.WriteFile(filepath.Join(project.folder, filename), []byte(content), 0o600); err != nil {
		project.t.Fatal(err)
	}
}

// table writes a migration that makes a table, and drops it again.
func (project *project) table(filename, table string) {
	project.write(filename, "-- "+table+"\n-- +up\nCREATE TABLE "+table+" (id INTEGER);\n\n-- +down\nDROP TABLE "+table+";\n")
}

func (project *project) migrate() {
	project.t.Helper()
	if err := project.driver().Migrate(project.folder); err != nil {
		project.t.Fatal(err)
	}
}

func (project *project) rollback(steps int) {
	project.t.Helper()
	if err := project.driver().Rollback(project.folder, steps); err != nil {
		project.t.Fatal(err)
	}
}

func (project *project) wantError(err error, part string) {
	project.t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		project.t.Errorf("error = %v, want one with %q", err, part)
	}
}

// want checks the tables, and that the migrations table has the same number of
// rows as recorded.
func (project *project) want(tables string, recorded int) {
	project.t.Helper()
	var got string
	var rows int
	err := project.database.QueryRow(`SELECT coalesce((SELECT group_concat(name, ' ') FROM (SELECT name FROM sqlite_master WHERE type = 'table' AND name <> 'migrations' ORDER BY name)), ''), (SELECT count(*) FROM migrations)`).Scan(&got, &rows)
	if err != nil {
		project.t.Fatal(err)
	}
	if got != tables || rows != recorded {
		project.t.Errorf("tables = %q with %d recorded, want %q with %d", got, rows, tables, recorded)
	}
}

func (project *project) execute(statement string) {
	project.t.Helper()
	if _, err := project.database.Exec(statement); err != nil {
		project.t.Fatal(err)
	}
}

func TestMigrateOnlyRunsTheUpSectionOnce(t *testing.T) {
	project := newProject(t)
	project.table("1_a.sql", "a")
	project.migrate()
	project.migrate()
	project.want("a", 1)
}

func TestRollbackUndoesTheLastBatch(t *testing.T) {
	project := newProject(t)
	project.table("1_a.sql", "a")
	project.migrate()
	project.table("2_b.sql", "b")
	project.table("3_c.sql", "c")
	project.migrate()
	project.want("a b c", 3)

	project.rollback(0)
	project.want("a", 1)
	project.migrate() // and they can run again
	project.want("a b c", 3)
	project.rollback(0)
	project.rollback(0)
	project.want("", 0)
	project.rollback(0) // nothing left is not an error
}

func TestRollbackSteps(t *testing.T) {
	project := newProject(t)
	for index, table := range []string{"a", "b", "c", "d"} {
		project.table(fmt.Sprintf("%d_%s.sql", index, table), table)
	}
	project.migrate()
	project.rollback(1)
	project.want("a b c", 3)
	project.rollback(2)
	project.want("a", 1)
	project.rollback(10)
	project.want("", 0)
	project.wantError(project.driver().Rollback(project.folder, -1), "can't roll back")
}

func TestRollbackRunsNewestFirst(t *testing.T) {
	project := newProject(t)
	project.table("1_a.sql", "a")
	project.write("2_column.sql", "-- +up\nALTER TABLE a ADD COLUMN extra TEXT;\n-- +down\nALTER TABLE a DROP COLUMN extra;\n")
	project.migrate()
	project.rollback(0) // the other way round, the column's table would be gone
	project.want("", 0)
}

func TestNothingIsRolledBackUnlessEverythingCanBe(t *testing.T) {
	for name, content := range map[string]string{
		"no markers":    "CREATE TABLE a (id INTEGER);",
		"no down":       "-- +up\nCREATE TABLE a (id INTEGER);",
		"only comments": "-- +up\nCREATE TABLE a (id INTEGER);\n-- +down\n-- can't be undone\n",
	} {
		t.Run(name, func(t *testing.T) {
			project := newProject(t)
			project.write("1_a.sql", content)
			project.table("2_b.sql", "b")
			project.migrate()
			project.wantError(project.driver().Rollback(project.folder, 0), "1_a.sql can't be rolled back")
			project.want("a b", 2)
		})
	}
	t.Run("file missing", func(t *testing.T) {
		project := newProject(t)
		project.table("1_a.sql", "a")
		project.table("2_b.sql", "b")
		project.migrate()
		os.Remove(filepath.Join(project.folder, "1_a.sql"))
		project.wantError(project.driver().Rollback(project.folder, 0), "1_a.sql")
		project.want("a b", 2)
	})
}

func TestFailingMigrationLeavesNothingBehind(t *testing.T) {
	project := newProject(t)
	project.table("1_a.sql", "a")
	project.write("2_b.sql", "-- +up\nCREATE TABLE b (id INTEGER);\nCREATE TABLE nonsense;\n-- +down\nDROP TABLE b;\n")
	project.wantError(project.driver().Migrate(project.folder), "2_b.sql")
	project.want("a", 1)
}

func TestFailingRollbackLeavesTheMigration(t *testing.T) {
	project := newProject(t)
	project.write("1_a.sql", "-- +up\nCREATE TABLE a (id INTEGER);\nCREATE TABLE b (id INTEGER);\n-- +down\nDROP TABLE a;\nDROP TABLE nope;\n")
	project.migrate()
	project.wantError(project.driver().Rollback(project.folder, 0), "1_a.sql")
	project.want("a b", 1)
}

func TestMistakesInAFileStopBeforeAnythingRuns(t *testing.T) {
	for part, content := range map[string]string{
		"unknown marker -- +dwon":       "-- +up\nCREATE TABLE b (id INTEGER);\n-- +dwon\nDROP TABLE b;\n",
		"more than one -- +up":          "-- +up\nCREATE TABLE b (id INTEGER);\n-- +up\nDROP TABLE b;\n",
		"no -- +up":                     "CREATE TABLE b (id INTEGER);\n-- +down\nDROP TABLE b;\n",
		"SQL before its first marker":   "CREATE TABLE b (id INTEGER);\n-- +up\n-- +down\nDROP TABLE b;\n",
		"uses PRAGMA foreign_keys":      "-- +up\nPRAGMA foreign_keys = OFF;\nCREATE TABLE b (id INTEGER);\n",
		"uses commit":                   "-- +up\nCREATE TABLE b (id INTEGER);\ncommit;\n",
		"doesn't work in a transaction": "-- +up\nCREATE TABLE b (id INTEGER);\n-- +down\n  pragma   foreign_keys=off;\n",
	} {
		t.Run(part, func(t *testing.T) {
			project := newProject(t)
			project.table("1_a.sql", "a")
			project.write("2_b.sql", content)
			project.wantError(project.driver().Migrate(project.folder), part)
			project.want("", 0)
		})
	}
}

// Rebuilding a table others refer to is why -- +no-transaction exists.
func TestNoTransaction(t *testing.T) {
	project := newProject(t)
	project.write("1_a.sql", `-- +up
CREATE TABLE a (id INTEGER PRIMARY KEY);
CREATE TABLE b (a_id INTEGER REFERENCES a(id) ON DELETE CASCADE);
INSERT INTO a VALUES (1);
INSERT INTO b VALUES (1);
`)
	project.write("2_rebuild.sql", `-- +no-transaction
-- +up
PRAGMA foreign_keys = ON;
PRAGMA foreign_keys = OFF;
CREATE TABLE a_new (id INTEGER PRIMARY KEY, name TEXT);
INSERT INTO a_new (id) SELECT id FROM a;
DROP TABLE a;
ALTER TABLE a_new RENAME TO a;
`)
	project.migrate()
	project.want("a b", 2)
	var rows int
	if err := project.database.QueryRow("SELECT count(*) FROM b").Scan(&rows); err != nil || rows != 1 {
		t.Errorf("rows in b = %d (%v), want 1", rows, err)
	}
}

func TestTriggerWithWindowsLineEndings(t *testing.T) {
	project := newProject(t)
	project.write("1_a.sql", strings.ReplaceAll(`-- +UP
CREATE TABLE a (id INTEGER PRIMARY KEY, changes INTEGER DEFAULT 0);
CREATE TRIGGER count_changes AFTER INSERT ON a
BEGIN
    UPDATE a SET changes = changes + 1;
END;
--   +down
DROP TABLE a;
`, "\n", "\r\n"))
	project.migrate()
	project.execute("INSERT INTO a (id) VALUES (1)")
	project.rollback(0)
	project.want("", 0)
}

// A database made by an earlier Going has no batch column.
func TestMigrationsFromBeforeBatches(t *testing.T) {
	project := newProject(t)
	project.execute(`CREATE TABLE migrations (id INTEGER PRIMARY KEY, filename TEXT UNIQUE NOT NULL, applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`)
	project.execute(`INSERT INTO migrations (filename) VALUES ('1_a.sql'), ('2_b.sql')`)
	project.execute(`CREATE TABLE a (id INTEGER)`)
	project.execute(`CREATE TABLE b (id INTEGER)`)
	project.table("1_a.sql", "a")
	project.table("2_b.sql", "b")

	// Which ones ran together isn't known, so it must not undo them all.
	project.wantError(project.driver().Rollback(project.folder, 0), "--step")
	project.want("a b", 2)

	project.table("3_c.sql", "c")
	project.migrate()
	project.rollback(0)
	project.want("a b", 2)
	project.rollback(1)
	project.want("a", 1)
}

func TestStatus(t *testing.T) {
	project := newProject(t)
	project.table("1_a.sql", "a")
	project.migrate()
	project.table("2_b.sql", "b")
	project.migrate()
	project.table("3_c.sql", "c")
	project.write("readme.txt", "not a migration")
	os.Remove(filepath.Join(project.folder, "1_a.sql"))

	statuses, err := project.driver().MigrationStatus(project.folder)
	if err != nil {
		t.Fatal(err)
	}
	want := []types.MigrationStatus{
		{Filename: "1_a.sql", Ran: true, Batch: 1, FileMissing: true},
		{Filename: "2_b.sql", Ran: true, Batch: 2},
		{Filename: "3_c.sql"},
	}
	if fmt.Sprint(statuses) != fmt.Sprint(want) {
		t.Errorf("statuses = %v, want %v", statuses, want)
	}
	project.want("a b", 2) // looking runs nothing
}

func TestMissingFolderIsAnError(t *testing.T) {
	project := newProject(t)
	project.wantError(project.driver().Migrate(filepath.Join(project.folder, "nope")), "nope")
}

func TestMigrateUsesTheDriversOwnDatabase(t *testing.T) {
	project := newProject(t)
	project.table("1_other.sql", "other")
	path := filepath.Join(t.TempDir(), "other.db")
	driver := drivers.CreateSQLiteCustom(context.Background(), path).Driver
	if err := driver.Migrate(project.folder); err != nil {
		t.Fatal(err)
	}
	if statuses, err := driver.Clone().MigrationStatus(project.folder); err != nil || len(statuses) != 1 || !statuses[0].Ran {
		t.Errorf("status = %v, %v", statuses, err)
	}
	var tables int
	if err := project.database.QueryRow("SELECT COUNT(*) FROM sqlite_master").Scan(&tables); err != nil || tables != 0 {
		t.Errorf("DB_PATH got %d tables, %v", tables, err)
	}
}
