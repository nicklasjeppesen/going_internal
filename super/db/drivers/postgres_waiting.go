package drivers

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nicklasjeppesen/going_internal/super/constants"

	"github.com/lib/pq"
)

// The pq driver waits for an answer from the database for as long as it takes. A
// database that hangs, or a network that is gone, never answers, and then the
// request would wait for ever. So here waiting has an end:
//
//   - When ctx is done, the pq driver asks the database to stop the query and waits
//     until it has. The connection itself gets a deadline then, so that ends too.
//   - When ctx has no deadline of its own, the database has answerLimit to answer.
//     It is the time without a word from it that counts, so many rows that are
//     read slowly are fine.
//
// The connection isn't used again after either of them.

const (
	// defaultAnswerLimit is for DB_ANSWER_TIMEOUT_MS when it is empty.
	defaultAnswerLimit = 30 * time.Second

	// stopWait is how long a query that is given up may wait for the database to
	// say that it has stopped, which it normally does at once. It is also how long
	// asking it may take: the pq driver waits for that too.
	stopWait = time.Second

	// connectWait is how long it may take to open a connection, also when nobody
	// has set a limit: database/sql opens some of them on its own.
	connectWait = 30 * time.Second
)

func answerLimit() time.Duration {
	milliseconds, err := strconv.Atoi(strings.TrimSpace(os.Getenv(constants.DB_ANSWER_TIMEOUT_MS)))
	if err != nil || milliseconds < 0 {
		return defaultAnswerLimit
	}
	return time.Duration(milliseconds) * time.Millisecond
}

// noAnswer is the error when the database hasn't answered within limit.
type noAnswer struct{ limit time.Duration }

func (err noAnswer) Error() string {
	return fmt.Sprintf("postgres: no answer within %s (%s)", err.limit, constants.DB_ANSWER_TIMEOUT_MS)
}

func (err noAnswer) Unwrap() error { return context.DeadlineExceeded }

type withoutLimit struct{}

// withoutAnswerLimit is ctx for what may take as long as it takes.
func withoutAnswerLimit(ctx context.Context) context.Context {
	return context.WithValue(ctx, withoutLimit{}, true)
}

// watch makes the connection stop waiting for the database when ctx is done, or
// when the database is silent for too long. Give the query the ctx it returns,
// and call finish with its error when the database has answered.
func (conn *postgresConn) watch(ctx context.Context) (_ context.Context, finish func(error) error) {
	silent := func(error) {}
	if limit := conn.connector.answerLimit; limit > 0 && ctx.Value(withoutLimit{}) == nil {
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			ctx, silent = context.WithCancelCause(ctx)
			conn.socket.onSilence(limit, func() { silent(noAnswer{limit}) })
		}
	}
	if ctx.Done() == nil {
		return ctx, func(err error) error { return err }
	}
	stop := context.AfterFunc(ctx, func() { conn.socket.giveUp(stopWait) })
	return ctx, func(err error) error {
		conn.socket.onSilence(0, nil)
		if !stop() {
			conn.stopped = ctx.Err() // it has a deadline now
		}
		err = whyGivenUp(ctx, err)
		silent(nil) // the query is over, so this only lets go of ctx
		return err
	}
}

// whyGivenUp is err, or why ctx is done when that is what err comes from.
func whyGivenUp(ctx context.Context, err error) error {
	if err == nil || ctx.Err() == nil {
		return err
	}
	if silence, ok := errors.AsType[noAnswer](context.Cause(ctx)); ok {
		return silence
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return ctx.Err()
	}
	return err
}

// answer runs work, which asks the database for something and doesn't take a ctx.
func (conn *postgresConn) answer(ctx context.Context, work func() error) error {
	_, finish := conn.watch(ctx)
	return finish(work())
}

func (conn *postgresConn) Ping(ctx context.Context) error {
	ctx, finish := conn.watch(ctx)
	return finish(conn.pqConn.Ping(ctx))
}

// BeginTx watches ctx until the transaction is over. BEGIN, COMMIT and ROLLBACK
// also have to be answered in time, but the app may take the time it needs
// between its queries.
func (conn *postgresConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	stop := context.AfterFunc(ctx, func() { conn.socket.giveUp(stopWait) })
	tx := &postgresTx{conn: conn, ctx: ctx, stop: stop}
	err := conn.answer(ctx, func() (err error) {
		tx.tx, err = conn.pqConn.BeginTx(ctx, options)
		return err
	})
	if err != nil {
		tx.over()
		return nil, err
	}
	return tx, nil
}

type postgresTx struct {
	tx   driver.Tx
	conn *postgresConn
	ctx  context.Context
	stop func() bool
}

// over is when ctx has nothing more to do with the connection.
func (tx *postgresTx) over() {
	if !tx.stop() {
		tx.conn.stopped = tx.ctx.Err()
	}
}

// Commit doesn't begin on a connection with a deadline: it could run out while
// the database commits, and then nobody knows whether it did.
func (tx *postgresTx) Commit() error {
	if err := tx.conn.stopped; err != nil {
		_ = tx.Rollback()
		return err
	}
	defer tx.over()
	return tx.conn.answer(tx.ctx, tx.tx.Commit)
}

func (tx *postgresTx) Rollback() error {
	defer tx.over()
	return tx.conn.answer(tx.ctx, tx.tx.Rollback)
}

// ─── The connection itself ───────────────────────────────────────────────────

// postgresSocket opens the network connection of a postgresConn, and keeps it, so
// it can get a deadline. The pq driver also opens one with it to stop a query.
type postgresSocket struct {
	net.Dialer
	mutex  sync.Mutex
	socket net.Conn
	isOpen bool // the database has answered, so what is opened now is to stop a query

	silence atomic.Pointer[silence]
}

// silence is what to do when the database says nothing for limit.
type silence struct {
	limit time.Duration
	then  func()
}

func (socket *postgresSocket) onSilence(limit time.Duration, then func()) {
	if then == nil {
		socket.silence.Store(nil)
		return
	}
	socket.silence.Store(&silence{limit, then})
}

// postgresLine is the network connection as the pq driver reads from it.
type postgresLine struct {
	net.Conn
	socket *postgresSocket
}

func (line *postgresLine) Read(into []byte) (int, error) {
	if silence := line.socket.silence.Load(); silence != nil {
		defer time.AfterFunc(silence.limit, silence.then).Stop()
	}
	return line.Conn.Read(into)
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
	return &postgresLine{Conn: opened, socket: socket}, nil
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
