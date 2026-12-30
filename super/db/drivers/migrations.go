package drivers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	types "github.com/nicklasjeppesen/going_internal/super/db/types"
)

// Migrations, shared by the SQLite and Postgres drivers.
//
// A migration is a .sql file, run in filename order. The markers split it into
// what the migration does and how to undo it:
//
//	-- +up
//	ALTER TABLE users ADD COLUMN phone TEXT;
//	-- +down
//	ALTER TABLE users DROP COLUMN phone;
//
// Each section runs in one transaction together with its row in the migrations
// table, so a failing migration leaves nothing behind. Some statements don't
// work in a transaction; a file with the marker -- +no-transaction runs without.
//
// A file without markers is only an up section, and runs without a transaction,
// as all files did before there were markers. It can't be rolled back.

// migration is one parsed file.
type migration struct {
	filename      string
	up            string
	down          string
	inTransaction bool
}

var (
	marker = regexp.MustCompile(`^\s*--\s*\+([A-Za-z][\w-]*)\s*$`)

	// outsideTransaction are statements that end the transaction or that SQLite
	// ignores in one. Ignoring "foreign_keys = OFF" is dangerous: dropping a
	// table then also deletes the rows that refer to it.
	outsideTransaction = regexp.MustCompile(`(?im)^\s*(COMMIT\b|PRAGMA\s+foreign_keys\b)`)

	comments = regexp.MustCompile(`(?s)--[^\n]*|/\*.*?\*/`)
)

// isBlank is true for SQL that is only comments and white space.
func isBlank(statements string) bool {
	return strings.TrimSpace(comments.ReplaceAllString(statements, "")) == ""
}

func parseMigration(filename, content string) (migration, error) {
	parsed := migration{filename: filename}
	sections := map[string]*strings.Builder{"": {}} // "" is what comes before the first marker
	section, noTransaction := "", false

	for line := range strings.Lines(content) {
		match := marker.FindStringSubmatch(strings.TrimRight(line, "\r\n"))
		if match == nil {
			sections[section].WriteString(line)
			continue
		}
		switch name := strings.ToLower(match[1]); name {
		case "no-transaction":
			noTransaction = true
		case "up", "down":
			if sections[name] != nil {
				return parsed, fmt.Errorf("%s has more than one -- +%s", filename, name)
			}
			section = name
			sections[name] = &strings.Builder{}
		default:
			// Not a comment: with a misspelled -- +down, the up section would
			// also undo itself.
			return parsed, fmt.Errorf("%s has an unknown marker -- +%s, use up, down or no-transaction", filename, match[1])
		}
	}

	if sections["up"] == nil {
		if sections["down"] != nil {
			return parsed, fmt.Errorf("%s has a -- +down but no -- +up", filename)
		}
		parsed.up = sections[""].String()
		return parsed, nil
	}
	if !isBlank(sections[""].String()) {
		return parsed, fmt.Errorf("%s has SQL before its first marker", filename)
	}
	parsed.up = sections["up"].String()
	if sections["down"] != nil && !isBlank(sections["down"].String()) {
		parsed.down = sections["down"].String()
	}
	parsed.inTransaction = !noTransaction
	if parsed.inTransaction {
		if match := outsideTransaction.FindString(comments.ReplaceAllString(parsed.up+"\n"+parsed.down, "")); match != "" {
			return parsed, fmt.Errorf("%s uses %s, which doesn't work in a transaction: add the marker -- +no-transaction", filename, strings.Join(strings.Fields(match), " "))
		}
	}
	return parsed, nil
}

func readMigration(folder, filename string) (migration, error) {
	content, err := os.ReadFile(filepath.Join(folder, filename))
	if err != nil {
		return migration{}, err
	}
	return parseMigration(filename, string(content))
}

// migrationFiles are the names of the .sql files in folder, in order.
func migrationFiles(folder string) ([]string, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	var filenames []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".sql") {
			filenames = append(filenames, entry.Name())
		}
	}
	slices.Sort(filenames)
	return filenames, nil
}

// migrator runs migrations on one connection.
type migrator struct {
	ctx        context.Context
	connection *sql.Conn
	folder     string
}

// migrate opens a migrator on database and hands it to run. createTable makes
// the migrations table when it is missing. lock, when there is one, keeps others
// from migrating at the same time.
func migrate(ctx context.Context, database *sql.DB, createTable, folder string, lock func(context.Context, *sql.Conn) (unlock func(), err error), run func(*migrator) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = withoutAnswerLimit(ctx) // making an index on a large table takes the time it takes
	connection, err := database.Conn(ctx)
	if err != nil {
		return fmt.Errorf("connect to the database: %w", err)
	}
	defer connection.Close()
	if lock != nil {
		unlock, err := lock(ctx, connection)
		if err != nil {
			return fmt.Errorf("lock the migrations: %w", err)
		}
		defer unlock()
	}
	if _, err := connection.ExecContext(ctx, createTable); err != nil {
		return fmt.Errorf("create the migrations table: %w", err)
	}
	// Tables made before batches were recorded have no batch column. Their rows
	// get batch 0.
	if _, err := connection.ExecContext(ctx, "SELECT batch FROM migrations WHERE 1 = 0"); err != nil {
		if _, err := connection.ExecContext(ctx, "ALTER TABLE migrations ADD COLUMN batch INTEGER NOT NULL DEFAULT 0"); err != nil {
			return fmt.Errorf("add batch to the migrations table: %w", err)
		}
	}
	return run(&migrator{ctx: ctx, connection: connection, folder: folder})
}

type appliedMigration struct {
	filename string
	batch    int64
}

// applied are the migrations that have run, the last one first.
func (migrator *migrator) applied() ([]appliedMigration, error) {
	rows, err := migrator.connection.QueryContext(migrator.ctx, "SELECT filename, batch FROM migrations ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var applied []appliedMigration
	for rows.Next() {
		var row appliedMigration
		if err := rows.Scan(&row.filename, &row.batch); err != nil {
			return nil, err
		}
		applied = append(applied, row)
	}
	return applied, rows.Err()
}

// execute runs statements and then record, which updates the migrations table.
func (migrator *migrator) execute(statements string, inTransaction bool, record string, arguments ...any) error {
	run := func(executor interface {
		ExecContext(context.Context, string, ...any) (sql.Result, error)
	}) error {
		if !isBlank(statements) {
			if _, err := executor.ExecContext(migrator.ctx, statements); err != nil {
				return err
			}
		}
		_, err := executor.ExecContext(migrator.ctx, record, arguments...)
		return err
	}
	if !inTransaction {
		return run(migrator.connection)
	}
	transaction, err := migrator.connection.BeginTx(migrator.ctx, nil)
	if err != nil {
		return err
	}
	if err := run(transaction); err != nil {
		return errors.Join(err, transaction.Rollback())
	}
	return transaction.Commit()
}

// up runs the migrations that haven't run yet, as one batch.
func (migrator *migrator) up() error {
	filenames, err := migrationFiles(migrator.folder)
	if err != nil {
		return err
	}
	applied, err := migrator.applied()
	if err != nil {
		return err
	}
	batch := int64(1)
	done := map[string]bool{}
	for _, row := range applied {
		done[row.filename] = true
		batch = max(batch, row.batch+1)
	}

	// Read them all first, so a mistake in the last one stops the first.
	var pending []migration
	for _, filename := range filenames {
		if done[filename] {
			continue
		}
		parsed, err := readMigration(migrator.folder, filename)
		if err != nil {
			return err
		}
		pending = append(pending, parsed)
	}
	for _, next := range pending {
		fmt.Printf("Running migration: %s\n", next.filename)
		if err := migrator.execute(next.up, next.inTransaction, "INSERT INTO migrations (filename, batch) VALUES ($1, $2)", next.filename, batch); err != nil {
			return fmt.Errorf("%s: %w", next.filename, err)
		}
	}
	return nil
}

// down rolls back the last steps migrations, or the whole last batch when steps
// is 0. Nothing is rolled back unless all of them can be.
func (migrator *migrator) down(steps int) error {
	if steps < 0 {
		return fmt.Errorf("can't roll back %d migrations", steps)
	}
	applied, err := migrator.applied()
	if err != nil {
		return err
	}
	if len(applied) == 0 {
		fmt.Println("Nothing to roll back")
		return nil
	}

	var selected []appliedMigration
	if steps > 0 {
		selected = applied[:min(steps, len(applied))]
	} else {
		batch := applied[0].batch
		if batch == 0 {
			return errors.New("the last migrations ran before Going recorded which ones ran together: say how many to roll back with --step")
		}
		for _, row := range applied {
			if row.batch == batch {
				selected = append(selected, row)
			}
		}
	}

	var rollbacks []migration
	for _, row := range selected {
		parsed, err := readMigration(migrator.folder, row.filename)
		if err != nil {
			return err
		}
		if parsed.down == "" {
			return fmt.Errorf("%s can't be rolled back: it has no -- +down section", row.filename)
		}
		rollbacks = append(rollbacks, parsed)
	}
	for _, next := range rollbacks {
		fmt.Printf("Rolling back: %s\n", next.filename)
		if err := migrator.execute(next.down, next.inTransaction, "DELETE FROM migrations WHERE filename = $1", next.filename); err != nil {
			return fmt.Errorf("%s: %w", next.filename, err)
		}
	}
	return nil
}

// status are all migrations in filename order: the files, and those that have
// run but whose file is gone.
func (migrator *migrator) status() ([]types.MigrationStatus, error) {
	filenames, err := migrationFiles(migrator.folder)
	if err != nil {
		return nil, err
	}
	applied, err := migrator.applied()
	if err != nil {
		return nil, err
	}
	batches := map[string]int64{}
	for _, row := range applied {
		batches[row.filename] = row.batch
	}
	var statuses []types.MigrationStatus
	for _, filename := range filenames {
		batch, ran := batches[filename]
		statuses = append(statuses, types.MigrationStatus{Filename: filename, Ran: ran, Batch: batch})
		delete(batches, filename)
	}
	for filename, batch := range batches {
		statuses = append(statuses, types.MigrationStatus{Filename: filename, Ran: true, Batch: batch, FileMissing: true})
	}
	slices.SortFunc(statuses, func(first, second types.MigrationStatus) int {
		return strings.Compare(first.Filename, second.Filename)
	})
	return statuses, nil
}

// migrationDriver is what differs between the databases.
type migrationDriver interface {
	withMigrator(folder string, run func(*migrator) error) error
}

func runMigrations(driver migrationDriver, folder string) error {
	if err := driver.withMigrator(folder, (*migrator).up); err != nil {
		return fmt.Errorf("migration failed: %w", err)
	}
	fmt.Println("All migrations executed successfully")
	return nil
}

func rollbackMigrations(driver migrationDriver, folder string, steps int) error {
	err := driver.withMigrator(folder, func(migrator *migrator) error { return migrator.down(steps) })
	if err != nil {
		return fmt.Errorf("rollback failed: %w", err)
	}
	return nil
}

func migrationStatus(driver migrationDriver, folder string) ([]types.MigrationStatus, error) {
	var statuses []types.MigrationStatus
	err := driver.withMigrator(folder, func(migrator *migrator) (err error) {
		statuses, err = migrator.status()
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("migration status: %w", err)
	}
	return statuses, nil
}
