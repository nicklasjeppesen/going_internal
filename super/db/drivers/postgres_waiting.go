package drivers

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"github.com/lib/pq"
)

// When ctx is done, the pq driver asks the database to stop the query, and then
// waits until it answers. A database that hangs, or a network that is gone,
// never does, so a request with a time limit could wait for ever. So here the
// connection itself gets a deadline then, and it isn't used again.

const (
	// stopWait is how long a query that is given up may wait for the database to
	// say that it has stopped, which it normally does at once. It is also how long
	// asking it may take: the pq driver waits for that too.
	stopWait = time.Second

	// connectWait is how long it may take to open a connection, also when nobody
	// has set a limit: database/sql opens some of them on its own.
	connectWait = 30 * time.Second
)

// watch makes the connection stop waiting for the database when ctx is done. Call
// finish with the error of the query when the database has answered.
func (conn *postgresConn) watch(ctx context.Context) (finish func(error) error) {
	if ctx.Done() == nil {
		return func(err error) error { return err }
	}
	stop := context.AfterFunc(ctx, func() { conn.socket.giveUp(stopWait) })
	return func(err error) error {
		if !stop() {
			conn.stopped = ctx.Err() // it has a deadline now
		}
		return whyGivenUp(ctx, err)
	}
}

// whyGivenUp is err, or why ctx is done when err only says that the deadline of
// the connection has passed.
func whyGivenUp(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil && errors.Is(err, os.ErrDeadlineExceeded) {
		return ctx.Err()
	}
	return err
}

func (conn *postgresConn) Ping(ctx context.Context) error {
	finish := conn.watch(ctx)
	return finish(conn.pqConn.Ping(ctx))
}

// BeginTx watches ctx until the transaction is over, for the pq driver waits for
// the answer to BEGIN, COMMIT and ROLLBACK without looking at it.
func (conn *postgresConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	finish := conn.watch(ctx)
	tx, err := conn.pqConn.BeginTx(ctx, options)
	if err != nil {
		return nil, finish(err)
	}
	return &postgresTx{tx: tx, conn: conn, finish: finish}, nil
}

type postgresTx struct {
	tx     driver.Tx
	conn   *postgresConn
	finish func(error) error
}

// Commit doesn't begin on a connection with a deadline: it could run out while
// the database commits, and then nobody knows whether it did.
func (tx *postgresTx) Commit() error {
	if err := tx.conn.stopped; err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.finish(tx.tx.Commit())
}

func (tx *postgresTx) Rollback() error { return tx.finish(tx.tx.Rollback()) }

// ─── The connection itself ───────────────────────────────────────────────────

// postgresSocket opens the network connection of a postgresConn, and keeps it, so
// it can get a deadline. The pq driver also opens one with it to stop a query.
type postgresSocket struct {
	net.Dialer
	mutex  sync.Mutex
	socket net.Conn
	isOpen bool // the database has answered, so what is opened now is to stop a query
}

func dialPostgres(ctx context.Context, connectionString string) (driver.Conn, *postgresSocket, error) {
	connector, err := pq.NewConnector(connectionString)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeoutCause(ctx, connectWait,
		fmt.Errorf("postgres: no connection within %s: %w", connectWait, context.DeadlineExceeded))
	defer cancel()

	socket := &postgresSocket{}
	connector.Dialer(socket)
	stop := context.AfterFunc(ctx, func() { socket.giveUp(0) })
	opened, err := connector.Connect(ctx)
	if !stop() { // ctx was done first, so the connection has a deadline
		if err == nil {
			_ = opened.Close()
		}
		return nil, nil, context.Cause(ctx)
	}
	if err != nil {
		return nil, nil, err
	}
	socket.mutex.Lock()
	defer socket.mutex.Unlock()
	socket.isOpen = true
	return opened, socket, nil
}

func (socket *postgresSocket) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	socket.mutex.Lock()
	isStopping := socket.isOpen
	socket.mutex.Unlock()
	if isStopping {
		deadline := time.Now().Add(stopWait)
		ctx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		opened, err := socket.Dialer.DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return opened, opened.SetDeadline(deadline)
	}

	opened, err := socket.Dialer.DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	socket.mutex.Lock()
	defer socket.mutex.Unlock()
	socket.socket = opened
	if ctx.Err() != nil { // giveUp may have been here before there was a socket
		return opened, opened.SetDeadline(time.Now())
	}
	return opened, nil
}

// DialTimeout is only here because pq.Dialer has it: the pq driver uses DialContext.
func (socket *postgresSocket) DialTimeout(network, address string, timeout time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return socket.DialContext(ctx, network, address)
}

// giveUp makes reading and writing fail after wait.
func (socket *postgresSocket) giveUp(wait time.Duration) {
	socket.mutex.Lock()
	defer socket.mutex.Unlock()
	if socket.socket != nil {
		_ = socket.socket.SetDeadline(time.Now().Add(wait))
	}
}
