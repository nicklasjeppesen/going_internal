package drivers

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	types "github.com/nicklasjeppesen/going_internal/super/db/types"
)

// The SQLite driver starts a goroutine for every row when the context can be
// cancelled, and the context of every request can. For most queries that costs
// more than reading the rows, and it makes the slowest answers much slower. So:
//
//   - A query that was quick the last time runs without: it is over before it
//     could be stopped. The context is still looked at between the rows.
//   - Any other query can be stopped while SQLite looks for the first row, which
//     is where the long work is, such as sorting. After that the context is
//     looked at between the rows.

// quickQuery is how long a quick query takes at most.
const quickQuery = 50 * time.Millisecond

// quickQueries are the queries that were quick the last time they ran.
var quickQueries sync.Map // sqliteQuery → struct{}

type sqliteQuery struct{ path, sql string }

// maxQuickQueries is how many are remembered; then it starts over.
const maxQuickQueries = 2000

var quickQueryCount atomic.Int64

// reading is one query that is being read.
type reading struct {
	ctx      context.Context // the caller's
	rows     *untilFirstRow  // the one the driver gets, or nil when the query is quick
	cancel   context.CancelFunc
	conn     *sql.Conn // held while the query runs, or nil
	query    sqliteQuery
	started  time.Time
	wasQuick bool
}

// startReading gives what to run the query on, and with which context. Call
// close when the rows are closed.
func startReading(ctx context.Context, db types.DBTX, path, query string) (*reading, types.DBTX, context.Context, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	read := &reading{ctx: ctx, query: sqliteQuery{path, query}}
	if ctx.Done() == nil {
		return read, db, ctx, nil
	}
	if err := ctx.Err(); err != nil {
		return read, nil, nil, err
	}
	if _, read.wasQuick = quickQueries.Load(read.query); !read.wasQuick {
		var cancellable context.Context
		cancellable, read.cancel = context.WithCancel(ctx)
		read.rows = &untilFirstRow{Context: cancellable}
		read.started = time.Now()
		return read, db, read.rows, nil
	}
	if pool, ok := db.(*sql.DB); ok { // waiting for a connection can take long, so that can be cancelled
		conn, err := pool.Conn(ctx)
		if err != nil {
			return read, nil, nil, err
		}
		read.conn, db = conn, connection{conn}
	}
	read.started = time.Now()
	return read, db, context.WithoutCancel(ctx), nil
}

// direct reads the rows from the driver itself, without database/sql taking each
// value out of the row and into another. ok is false when the query can't be read
// like that; then nothing has run. each gets the row as pointers to an any, as
// rows.Scan would fill them, and reading stops when it returns false.
func (read *reading) direct(columns int, params []any, each func(values []any) bool) (ok bool, err error) {
	if read.conn == nil {
		return false, nil
	}
	arguments := make([]driver.NamedValue, len(params))
	for index, param := range params {
		if _, named := param.(sql.NamedArg); named {
			return false, nil
		}
		value, err := driver.DefaultParameterConverter.ConvertValue(param)
		if err != nil {
			return false, nil // database/sql explains it
		}
		arguments[index] = driver.NamedValue{Ordinal: index + 1, Value: value}
	}
	err = read.conn.Raw(func(connection any) error {
		queryer, canQuery := connection.(driver.QueryerContext)
		if !canQuery {
			return nil
		}
		ok = true
		rows, err := queryer.QueryContext(context.WithoutCancel(read.ctx), read.query.sql, arguments)
		if err != nil {
			return err
		}
		defer rows.Close()
		row := make([]driver.Value, columns)
		for {
			if err := rows.Next(row); err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
			if err := read.ctx.Err(); err != nil {
				return err
			}
			values := scanTargets(columns)
			for index, value := range row {
				*(values[index].(*any)) = value
			}
			if !each(values) {
				return nil
			}
		}
	})
	return ok, err
}

// row is called for each row, before it is read. The error is why to stop.
func (read *reading) row() error {
	if read.rows != nil {
		read.rows.read.Store(true)
	}
	return read.ctx.Err()
}

func (read *reading) close() {
	if read.conn != nil {
		_ = read.conn.Close() // gives it back to the pool
	}
	if read.cancel != nil {
		read.cancel()
	}
	if read.started.IsZero() {
		return
	}
	switch quick := time.Since(read.started) < quickQuery && read.ctx.Err() == nil; {
	case quick && !read.wasQuick:
		if quickQueryCount.Add(1) > maxQuickQueries {
			quickQueries.Clear()
			quickQueryCount.Store(1)
		}
		quickQueries.Store(read.query, struct{}{})
	case !quick && read.wasQuick:
		quickQueries.Delete(read.query)
	}
}

// connection is a *sql.Conn with the methods of DBTX that take no context.
type connection struct{ *sql.Conn }

func (conn connection) Exec(query string, args ...any) (sql.Result, error) {
	return conn.ExecContext(context.Background(), query, args...)
}

func (conn connection) Query(query string, args ...any) (*sql.Rows, error) {
	return conn.QueryContext(context.Background(), query, args...)
}

func (conn connection) QueryRow(query string, args ...any) *sql.Row {
	return conn.QueryRowContext(context.Background(), query, args...)
}

// untilFirstRow can be cancelled until read is set.
type untilFirstRow struct {
	context.Context
	read atomic.Bool
}

func (ctx *untilFirstRow) Done() <-chan struct{} {
	if ctx.read.Load() {
		return nil
	}
	return ctx.Context.Done()
}
