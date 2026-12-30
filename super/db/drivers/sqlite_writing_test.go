package drivers

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mattn/go-sqlite3"
)

func writingPool(t *testing.T, options string) (pool *sql.DB, path string) {
	t.Cleanup(ResetPools)
	path = filepath.Join(t.TempDir(), "writing.db")
	pool = sharedPool("sqlite3", sqliteDSN(path+options))
	run(t, pool, `CREATE TABLE notes (id INTEGER PRIMARY KEY, body BLOB)`)
	return pool, path
}

func takeTurn(t *testing.T, pool *sql.DB) (done func()) {
	t.Helper()
	done, err := TakeTurn(context.Background(), pool)
	if err != nil {
		t.Fatal(err)
	}
	return done
}

func TestSQLiteWritersAreServedInOrder(t *testing.T) {
	pool, _ := writingPool(t, "")
	done := takeTurn(t, pool)
	var group sync.WaitGroup
	var served []int
	for number := range 8 {
		group.Go(func() {
			done, err := TakeTurn(context.Background(), pool)
			if err != nil {
				t.Error(err)
				return
			}
			served = append(served, number) // only one at a time is here
			done()
		})
		time.Sleep(20 * time.Millisecond) // so they come in order
	}
	done()
	done() // does nothing: it is another's turn now
	group.Wait()
	if want := []int{0, 1, 2, 3, 4, 5, 6, 7}; !slices.Equal(served, want) {
		t.Errorf("served in the order %v, want %v", served, want)
	}
}

func TestSQLiteWriterGivesUp(t *testing.T) {
	pool, _ := writingPool(t, "?_busy_timeout=100")
	defer takeTurn(t, pool)()

	begun := time.Now()
	_, err := TakeTurn(context.Background(), pool)
	if busy, ok := errors.AsType[sqlite3.Error](err); !ok || busy.Code != sqlite3.ErrBusy || err.Error() != "database is locked" {
		t.Errorf("after busy_timeout the error is %v, want database is locked", err)
	}
	if took := time.Since(begun); took < 100*time.Millisecond || took > time.Second {
		t.Errorf("it waited %s, want 100ms", took)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := TakeTurn(ctx, pool); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("when ctx is done the error is %v", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := TakeTurn(cancelled, pool); !errors.Is(err, context.Canceled) {
		t.Errorf("when ctx was done before, the error is %v", err)
	}
}

func TestOnlyWritersOnASQLiteFileWait(t *testing.T) {
	t.Cleanup(ResetPools)
	memory := sharedPool("sqlite3", ":memory:")
	pool, _ := writingPool(t, "")
	takeTurn(t, memory)
	takeTurn(t, memory) // nobody waits here
	defer takeTurn(t, pool)()

	tx, err := pool.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	done, err := TakeTurn(context.Background(), tx)
	if err != nil {
		t.Fatal(err)
	}
	done()
	var count int
	if err := pool.QueryRow(`SELECT count(*) FROM notes`).Scan(&count); err != nil {
		t.Errorf("reading while another writes: %v", err)
	}
}

// walSize writes in turn until as many MB are written, and is the largest size
// of the -wal file.
func walSize(t *testing.T, pool *sql.DB, path string, megabytes int) (largest int64) {
	t.Helper()
	body := make([]byte, 1<<18)
	for range megabytes * 4 {
		done := takeTurn(t, pool)
		run(t, pool, `INSERT INTO notes (body) VALUES (?)`, body)
		done()
		if file, err := os.Stat(path + "-wal"); err == nil {
			largest = max(largest, file.Size())
		}
	}
	return largest
}

func TestTheWALStaysSmallWhileSomebodyReads(t *testing.T) {
	pool, path := writingPool(t, "")
	var isOver atomic.Bool
	var readers sync.WaitGroup
	for range 8 { // there is always one who reads
		readers.Go(func() {
			for !isOver.Load() {
				var count int
				if err := pool.QueryRow(`SELECT count(*) FROM notes WHERE id < 20`).Scan(&count); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	const written = 120
	largest := walSize(t, pool, path, written)
	isOver.Store(true)
	readers.Wait()
	if largest > 4*maxWAL {
		t.Errorf("the -wal file became %d MB", largest>>20)
	}
	var count int
	if err := pool.QueryRow(`SELECT count(*) FROM notes WHERE length(body) = 262144`).Scan(&count); err != nil || count != written*4 {
		t.Errorf("there are %d rows, want %d: %v", count, written*4, err)
	}
}

// Someone who reads for a long time keeps the file from being emptied. Others can
// still write meanwhile, and it is emptied afterwards.
func TestTheWALIsEmptiedAfterALongRead(t *testing.T) {
	pool, path := writingPool(t, "")
	run(t, pool, `INSERT INTO notes (body) VALUES ('1'), ('2')`)
	rows, err := pool.Query(`SELECT id FROM notes`)
	if err != nil {
		t.Fatal(err)
	}
	rows.Next()
	begun := time.Now()
	if largest := walSize(t, pool, path, 40); largest < maxWAL {
		t.Fatalf("the -wal file is only %d MB, so this tests nothing", largest>>20)
	}
	if took := time.Since(begun); took > 5*time.Second {
		t.Errorf("writing took %s", took)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		walSize(t, pool, path, 1)
		if file, err := os.Stat(path + "-wal"); err == nil && file.Size() < maxWAL {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the -wal file is still large")
		}
	}
}
