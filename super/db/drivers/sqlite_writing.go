package drivers

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	types "github.com/nicklasjeppesen/going_internal/super/db/types"

	"github.com/mattn/go-sqlite3"
)

// SQLite allows one writer at a time. When the database is locked, SQLite sleeps
// and tries again, longer and longer, so with many writers a few of them wait
// until they give up with "database is locked", while others go first. And all
// that time they hold connections that the readers need. So here the writers of
// an app stand in line, in the order they came, before they take a connection.
//
// A write takes its turn when it is not in a transaction, and a transaction takes
// one for all of it. Reading never waits. SQLite's own waiting is still there,
// for other processes and for raw SQL, which doesn't stand in the line.

// maxWAL is how large the -wal file may be before it is emptied.
const maxWAL = 16 << 20

const (
	// readersWait is how long emptying the -wal file waits for those who read
	// from it. Nobody can write in that time.
	readersWait = 200 * time.Millisecond

	// emptyAgain is how long to wait when somebody read from it for longer.
	emptyAgain = time.Second
)

// sqliteLines has the line of each database file: *sql.DB → *sqliteLine.
var sqliteLines sync.Map

type sqliteLine struct {
	pool *sql.DB
	turn chan struct{} // has a value while somebody writes; those who wait are served in order
	wait time.Duration // busy_timeout: how long to wait for a turn
	wal  string

	isEmptying atomic.Bool
	notBefore  atomic.Int64 // Unix milliseconds
}

// newSQLiteLine is the line for the database in dsn, or nil when it isn't a file.
func newSQLiteLine(pool *sql.DB, dsn string) *sqliteLine {
	path, query, _ := strings.Cut(dsn, "?")
	path = strings.TrimPrefix(path, "file:")
	if path == "" || strings.Contains(dsn, ":memory:") || strings.Contains(dsn, "mode=memory") {
		return nil
	}
	line := &sqliteLine{pool: pool, turn: make(chan struct{}, 1), wal: path + "-wal", wait: 5 * time.Second}
	params, _ := url.ParseQuery(query)
	for _, name := range []string{"_busy_timeout", "_timeout"} {
		if milliseconds, err := strconv.Atoi(params.Get(name)); err == nil {
			line.wait = time.Duration(milliseconds) * time.Millisecond
		}
	}
	return line
}

// TakeTurn waits until it is ctx's turn to write on db. Call done when it has
// written; more than once does nothing. It only waits when db is the pool of a
// SQLite file: who has a transaction has the turn already.
func TakeTurn(ctx context.Context, db types.DBTX) (done func(), err error) {
	pool, ok := db.(*sql.DB)
	if !ok {
		return func() {}, nil
	}
	known, ok := sqliteLines.Load(pool)
	if !ok {
		return func() {}, nil
	}
	line := known.(*sqliteLine)
	if err := line.take(ctx); err != nil {
		return nil, err
	}
	return sync.OnceFunc(func() {
		<-line.turn
		line.keepSmall()
	}), nil
}

func (line *sqliteLine) take(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case line.turn <- struct{}{}:
		return nil
	default:
	}
	timer := time.NewTimer(line.wait)
	defer timer.Stop()
	select {
	case line.turn <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return sqlite3.Error{Code: sqlite3.ErrBusy} // "database is locked", as SQLite says it
	}
}

// keepSmall empties the -wal file when it has become large. SQLite moves what is
// in it to the database on its own, but it only starts over in the file at a
// moment when nobody reads from it. In a busy app that moment never comes, and
// the file grows for as long as it is busy.
func (line *sqliteLine) keepSmall() {
	file, err := os.Stat(line.wal)
	if err != nil || file.Size() < maxWAL || time.Now().UnixMilli() < line.notBefore.Load() || !line.isEmptying.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer line.isEmptying.Store(false)
		if err := line.empty(); err != nil {
			line.notBefore.Store(time.Now().Add(emptyAgain).UnixMilli())
			slog.Debug("the -wal file could not be emptied now", "file", line.wal, "error", err)
		}
	}()
}

func (line *sqliteLine) empty() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := line.pool.Conn(ctx) // before the turn, so nobody waits for this to get one
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := line.take(ctx); err != nil {
		return err
	}
	defer func() { <-line.turn }()

	setWait := func(wait time.Duration) error {
		_, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout = %d", wait.Milliseconds()))
		return err
	}
	if err := setWait(readersWait); err != nil {
		return err
	}
	defer func() { _ = setWait(line.wait) }()
	var isBusy, inFile, moved int
	if err := conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&isBusy, &inFile, &moved); err != nil {
		return err
	}
	if isBusy != 0 {
		return sqlite3.Error{Code: sqlite3.ErrBusy}
	}
	return nil
}
