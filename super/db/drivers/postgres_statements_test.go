package drivers

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lib/pq"
)

// These need a PostgreSQL database, whose connection string is in
// GOING_TEST_POSTGRES. They make and drop the table statement_test.
func postgresPool(t *testing.T, options string) *sql.DB {
	connectionString := os.Getenv("GOING_TEST_POSTGRES")
	if connectionString == "" {
		t.Skip("GOING_TEST_POSTGRES is not set")
	}
	t.Cleanup(ResetPools)
	pool := sharedPool("postgres", connectionString+options)
	pool.SetMaxOpenConns(1) // one connection, so its prepared queries can be counted
	run(t, pool, `DROP TABLE IF EXISTS statement_test`)
	run(t, pool, `CREATE TABLE statement_test (id BIGSERIAL PRIMARY KEY, name TEXT, size INTEGER, data JSONB, raw BYTEA)`)
	run(t, pool, `INSERT INTO statement_test (name, size) VALUES ('one', 1), ('two', 2)`)
	return pool
}

func run(t *testing.T, on interface {
	Exec(string, ...any) (sql.Result, error)
}, query string, args ...any) {
	t.Helper()
	if _, err := on.Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

const sizeOf = `SELECT size FROM statement_test WHERE name = $1`

func wantSize(t *testing.T, on interface {
	QueryRow(string, ...any) *sql.Row
}, name, want string) {
	t.Helper()
	var size string
	if err := on.QueryRow(sizeOf, name).Scan(&size); err != nil || size != want {
		t.Fatalf("the size of %s = %q, %v; want %s", name, size, err, want)
	}
}

func prepared(t *testing.T, pool *sql.DB) (count int) {
	t.Helper()
	if err := pool.QueryRow(`SELECT count(*) FROM pg_prepared_statements`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestPostgresPreparesAQueryTheSecondTime(t *testing.T) {
	pool := postgresPool(t, "")
	for run, want := range []int{0, 1, 1, 1} {
		wantSize(t, pool, "two", "2")
		if got := prepared(t, pool); got != want {
			t.Fatalf("after run %d there are %d prepared queries, want %d", run+1, got, want)
		}
	}
}

func TestPostgresForgetsTheQueryUsedTheLongestAgo(t *testing.T) {
	pool := postgresPool(t, "")
	for number := range maxStatements + 20 {
		for range 2 {
			var got int
			if err := pool.QueryRow(fmt.Sprintf(`SELECT %d + $1::int`, number), 1).Scan(&got); err != nil || got != number+1 {
				t.Fatal(got, err)
			}
		}
	}
	if got := prepared(t, pool); got != maxStatements {
		t.Fatalf("%d prepared queries, want %d", got, maxStatements)
	}
}

func TestPostgresWritesTheSameValuesPrepared(t *testing.T) {
	pool := postgresPool(t, "")
	for number := range 4 {
		var name, data, raw string
		err := pool.QueryRow(`INSERT INTO statement_test (name, size, data, raw) VALUES ($1, $2, $3, $4) RETURNING name, data->>'a', encode(raw, 'hex')`,
			nil, number, []byte(`{"a":"b"}`), []byte{0, 255, '\\'}).Scan(new(sql.NullString), &data, &raw)
		if err != nil || name != "" || data != "b" || raw != "00ff5c" {
			t.Fatalf("run %d: %q %q %v", number+1, data, raw, err)
		}
	}
	result, err := pool.Exec(`UPDATE statement_test SET name = $1 WHERE name IS NULL`, "none")
	if count, _ := result.RowsAffected(); err != nil || count != 4 {
		t.Fatal(count, err)
	}
	result, err = pool.Exec(`UPDATE statement_test SET name = $1 WHERE name IS NULL`, "none")
	if count, _ := result.RowsAffected(); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestPostgresRunsAQueryWhoseColumnChanged(t *testing.T) {
	pool := postgresPool(t, "")
	for range 3 {
		wantSize(t, pool, "two", "2")
	}
	run(t, pool, `ALTER TABLE statement_test ALTER size TYPE TEXT USING size || ' m'`)
	for range 3 {
		wantSize(t, pool, "two", "2 m")
	}
	if got := prepared(t, pool); got != 1 {
		t.Fatalf("%d prepared queries, want 1", got)
	}
}

func TestPostgresRunsAQueryAfterDiscardAll(t *testing.T) {
	pool := postgresPool(t, "")
	for range 3 {
		wantSize(t, pool, "two", "2")
	}
	run(t, pool, `DISCARD ALL`)
	for range 3 {
		wantSize(t, pool, "two", "2")
	}
}

func TestPostgresSaysWhyATransactionFailed(t *testing.T) {
	pool := postgresPool(t, "")
	for range 3 {
		wantSize(t, pool, "two", "2")
	}
	run(t, pool, `ALTER TABLE statement_test ALTER size TYPE TEXT`)
	tx, err := pool.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(sizeOf, "two").Scan(new(string)); err == nil || !strings.Contains(err.Error(), "cached plan") {
		t.Fatalf("err = %v, want the first refusal", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	tx, err = pool.Begin()
	if err != nil {
		t.Fatal(err)
	}
	wantSize(t, tx, "two", "2")
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresAnswersAfterAFailedQuery(t *testing.T) {
	pool := postgresPool(t, "")
	for range 4 {
		_, err := pool.Exec(`INSERT INTO statement_test (id, name) VALUES ($1, $2)`, 1, "again")
		if failed, ok := err.(*pq.Error); !ok || failed.Code != "23505" {
			t.Fatalf("err = %v, want a unique violation", err)
		}
		wantSize(t, pool, "two", "2")
	}
}

func TestPostgresKeepsRowsApart(t *testing.T) {
	pool := postgresPool(t, "")
	for range 2 {
		wantSize(t, pool, "two", "2")
	}
	const larger = `SELECT size FROM statement_test WHERE size > $1`
	for round := range 3 { // the rows are of a query that isn't prepared, and then of one that is
		tx, err := pool.Begin()
		if err != nil {
			t.Fatal(err)
		}
		rows, err := tx.Query(larger, 0)
		if err != nil {
			t.Fatal(err)
		}
		if !rows.Next() {
			t.Fatal("no rows")
		}
		if err := tx.QueryRow(sizeOf, "two").Scan(new(string)); err == nil {
			t.Fatalf("round %d: a query ran in the middle of another's rows", round)
		}
		if _, err := tx.Exec(`SELECT 1`); err == nil {
			t.Fatalf("round %d: a statement ran in the middle of a query's rows", round)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
		wantSize(t, tx, "two", "2")
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPostgresStopsAPreparedQuery(t *testing.T) {
	pool := postgresPool(t, "")
	const sleep = `SELECT pg_sleep($1)`
	for range 2 {
		run(t, pool, sleep, 0)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := pool.ExecContext(ctx, sleep, 5); err == nil || time.Since(started) > 2*time.Second {
		t.Fatalf("err = %v after %v", err, time.Since(started))
	}
	for range 50 {
		wantSize(t, pool, "two", "2")
	}
}

func TestPostgresCopies(t *testing.T) {
	pool := postgresPool(t, "")
	tx, err := pool.Begin()
	if err != nil {
		t.Fatal(err)
	}
	statement, err := tx.Prepare(pq.CopyIn("statement_test", "name", "size"))
	if err != nil {
		t.Fatal(err)
	}
	run(t, statementExec{statement}, "", "three", 3)
	run(t, statementExec{statement}, "")
	if err := statement.Close(); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		wantSize(t, pool, "three", "3")
	}
}

type statementExec struct{ *sql.Stmt }

func (statement statementExec) Exec(_ string, args ...any) (sql.Result, error) {
	return statement.Stmt.Exec(args...)
}

func TestPostgresLeavesBinaryParametersAlone(t *testing.T) {
	pool := postgresPool(t, " binary_parameters=yes")
	for range 3 {
		wantSize(t, pool, "two", "2")
	}
	if got := prepared(t, pool); got != 0 {
		t.Fatalf("%d prepared queries, want none", got)
	}
}

func TestPostgresAnswersManyAtOnce(t *testing.T) {
	pool := postgresPool(t, "")
	pool.SetMaxOpenConns(8)
	var work sync.WaitGroup
	for worker := range 32 {
		work.Go(func() {
			for number := range 100 {
				ctx, cancel := context.WithCancel(context.Background())
				if number%10 == 0 {
					time.AfterFunc(time.Duration(worker)*20*time.Microsecond, cancel)
				}
				want := worker*1000 + number
				var got int
				err := pool.QueryRowContext(ctx, `SELECT $1::int + size - 1 FROM statement_test WHERE name = $2`, want, "one").Scan(&got)
				if stopped := ctx.Err() != nil; !stopped && err != nil || err == nil && got != want {
					t.Errorf("got %d, %v; want %d", got, err, want)
				}
				cancel()
			}
		})
	}
	work.Wait()
}
