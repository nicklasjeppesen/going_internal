package drivers

import (
	"container/list"
	"context"
	"database/sql/driver"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lib/pq"
)

// The pq driver goes to the database twice for a query with values: once to
// prepare it, and once with the values. And Postgres reads and plans the same
// query again each time. So each connection keeps the queries it runs again and
// again prepared, and then it goes there once:
//
//   - The first time a connection runs a query, nothing is kept. Many queries
//     only run once.
//   - Postgres refuses a prepared query when a column has got another type. The
//     query then runs as it did before, and every connection starts over.
//   - A connection string with binary_parameters=yes goes there once already, and
//     is for a PgBouncer that prepared queries don't work with. It is left alone.

// maxStatements is how many queries a connection remembers. The one that was used
// the longest ago is forgotten first.
const maxStatements = 256

var errReading = errors.New("postgres: the rows of another query are still being read on this connection")

// postgresConnector opens the connections of a pool.
type postgresConnector struct {
	connectionString string
	changes          atomic.Int64  // how many times a prepared query was refused
	answerLimit      time.Duration // how long the database may take to answer, or 0 for no limit
}

func newPostgresConnector(connectionString string) *postgresConnector {
	return &postgresConnector{connectionString: connectionString, answerLimit: answerLimit()}
}

func (connector *postgresConnector) Driver() driver.Driver { return pq.Driver{} }

func (connector *postgresConnector) Connect(ctx context.Context) (driver.Conn, error) {
	opened, socket, err := dialPostgres(ctx, connector.connectionString)
	if err != nil {
		return nil, err
	}
	conn, ok := opened.(pqConn)
	if !ok {
		return opened, nil
	}
	return &postgresConn{pqConn: conn, connector: connector, socket: socket, changes: connector.changes.Load(),
		isBinary:   strings.Contains(connector.connectionString, "binary_parameters"),
		statements: map[string]*list.Element{}, recent: list.New()}, nil
}

// pqConn is what database/sql uses of a connection of the pq package.
type pqConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.NamedValueChecker
	driver.Pinger
	driver.QueryerContext
	driver.SessionResetter
	driver.Validator
}

// postgresConn is one connection. database/sql uses it from one goroutine at a time.
type postgresConn struct {
	pqConn
	connector  *postgresConnector
	socket     *postgresSocket
	isBinary   bool  // it never keeps a query prepared
	changes    int64 // the connector's, when statements was last emptied
	statements map[string]*list.Element
	recent     *list.List // of *postgresStatement, the last used first
	isReading  bool       // the rows of a query aren't closed yet
	isCopying  bool       // it has been used for a COPY, which only the pq package keeps apart from queries
	stopped    error      // why a query was stopped; then the connection isn't used again
}

// postgresStatement is a query the connection has run.
type postgresStatement struct {
	query    string
	prepared pqStatement // nil until the query runs again
}

type pqStatement interface {
	driver.Stmt
	driver.StmtExecContext
	driver.StmtQueryContext
}

func (conn *postgresConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := conn.isFree(); err != nil {
		return nil, err
	}
	ctx, finish := conn.watch(ctx)
	statement, err := conn.statement(ctx, query, args)
	if err != nil {
		return nil, finish(err)
	}
	if statement == nil {
		return conn.reading(ctx, false, finish)(conn.pqConn.QueryContext(ctx, query, args))
	}
	rows, err := statement.QueryContext(ctx, args)
	if conn.isRefused(err) {
		again, errAgain := conn.pqConn.QueryContext(ctx, query, args)
		return conn.reading(ctx, false, finish)(again, unlessAborted(errAgain, err))
	}
	return conn.reading(ctx, true, finish)(rows, err)
}

func (conn *postgresConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if err := conn.isFree(); err != nil {
		return nil, err
	}
	ctx, finish := conn.watch(ctx)
	statement, err := conn.statement(ctx, query, args)
	if err != nil {
		return nil, finish(err)
	}
	if statement == nil {
		result, err := conn.pqConn.ExecContext(ctx, query, args)
		return result, finish(err)
	}
	result, err := statement.ExecContext(ctx, args)
	if conn.isRefused(err) {
		again, errAgain := conn.pqConn.ExecContext(ctx, query, args)
		return again, finish(unlessAborted(errAgain, err))
	}
	conn.stopWith(ctx)
	return result, finish(err)
}

// PrepareContext is for a query the app prepares itself, and for pq.CopyIn.
func (conn *postgresConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if start := strings.TrimSpace(query); len(start) >= 4 && strings.EqualFold(start[:4], "COPY") {
		conn.isCopying = true
	}
	ctx, finish := conn.watch(ctx)
	statement, err := conn.pqConn.PrepareContext(ctx, query)
	return statement, finish(err)
}

// IsValid is false when database/sql must not use the connection again.
func (conn *postgresConn) IsValid() bool {
	return conn.stopped == nil && conn.pqConn.IsValid()
}

func (conn *postgresConn) isFree() error {
	if conn.stopped != nil {
		return conn.stopped
	}
	if conn.isReading {
		return errReading
	}
	return nil
}

// stopWith is called after a prepared query. When ctx is done, the database may
// have been asked to stop the query, and that could reach it so late that it
// stops the next one instead.
func (conn *postgresConn) stopWith(ctx context.Context) {
	if err := ctx.Err(); err != nil {
		conn.stopped = err
	}
}

// statement is query prepared, or nil when it should run as it is.
func (conn *postgresConn) statement(ctx context.Context, query string, args []driver.NamedValue) (pqStatement, error) {
	if len(args) == 0 || conn.isCopying || conn.isBinary { // the first goes to the database once already
		return nil, nil
	}
	if changes := conn.connector.changes.Load(); changes != conn.changes {
		conn.changes = changes
		if err := conn.forget(0); err != nil {
			return nil, err
		}
	}
	element, isKnown := conn.statements[query]
	if !isKnown {
		if err := conn.forget(maxStatements - 1); err != nil {
			return nil, err
		}
		conn.statements[query] = conn.recent.PushFront(&postgresStatement{query: query})
		return nil, nil
	}
	conn.recent.MoveToFront(element)
	statement := element.Value.(*postgresStatement)
	if statement.prepared == nil {
		prepared, err := conn.pqConn.PrepareContext(ctx, query)
		if err != nil {
			return nil, err
		}
		statement.prepared, _ = prepared.(pqStatement)
	}
	return statement.prepared, nil
}

// forget drops the queries used the longest ago, until there are at most left.
func (conn *postgresConn) forget(left int) error {
	for conn.recent.Len() > left {
		statement := conn.recent.Remove(conn.recent.Back()).(*postgresStatement)
		delete(conn.statements, statement.query)
		if statement.prepared == nil {
			continue
		}
		if err := statement.prepared.Close(); err != nil {
			return err
		}
	}
	return nil
}

// isRefused is whether Postgres wouldn't run a prepared query, that can run when
// it isn't prepared: a column has got another type, or something on the
// connection has dropped its prepared queries (DISCARD ALL). Nothing has run.
func (conn *postgresConn) isRefused(err error) bool {
	refusal, ok := errors.AsType[*pq.Error](err)
	if !ok {
		return false
	}
	isRefused := refusal.Code == "26000" || refusal.Code == "0A000" && strings.Contains(refusal.Message, "cached plan")
	if isRefused {
		conn.connector.changes.Add(1)
	}
	return isRefused
}

// unlessAborted is err, or refusal when err only says that the transaction failed
// before: a refused query can't be run again in the same transaction.
func unlessAborted(err, refusal error) error {
	if failed, ok := errors.AsType[*pq.Error](err); ok && failed.Code == "25P02" {
		return refusal
	}
	return err
}

// pqRows is what database/sql uses of the rows of the pq package.
type pqRows interface {
	driver.Rows
	driver.RowsNextResultSet
	driver.RowsColumnTypeScanType
	driver.RowsColumnTypeDatabaseTypeName
	driver.RowsColumnTypeLength
	driver.RowsColumnTypePrecisionScale
}

// postgresRows tells the connection when they are closed.
type postgresRows struct {
	pqRows
	conn       *postgresConn
	ctx        context.Context
	isPrepared bool
	finish     func(error) error
}

// reading takes the answer of a query, and marks the connection as busy until
// its rows are closed.
func (conn *postgresConn) reading(ctx context.Context, isPrepared bool, finish func(error) error) func(driver.Rows, error) (driver.Rows, error) {
	return func(rows driver.Rows, err error) (driver.Rows, error) {
		if err != nil {
			if isPrepared {
				conn.stopWith(ctx)
			}
			return nil, finish(err)
		}
		known, ok := rows.(pqRows)
		if !ok {
			return rows, finish(nil)
		}
		conn.isReading = true
		return &postgresRows{pqRows: known, conn: conn, ctx: ctx, isPrepared: isPrepared, finish: finish}, nil
	}
}

func (rows *postgresRows) Next(values []driver.Value) error {
	return whyGivenUp(rows.ctx, rows.pqRows.Next(values))
}

func (rows *postgresRows) Close() error {
	err := rows.pqRows.Close()
	if rows.conn.isReading = false; rows.isPrepared {
		rows.conn.stopWith(rows.ctx)
	}
	return rows.finish(err)
}
