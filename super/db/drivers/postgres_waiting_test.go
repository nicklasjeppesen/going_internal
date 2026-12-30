package drivers

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"os"
	"regexp"
	"sync"
	"testing"
	"time"
)

// silentServer takes connections and never answers.
func silentServer(t *testing.T) (port string) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			if _, err := listener.Accept(); err != nil {
				return
			}
		}
	}()
	_, port, _ = net.SplitHostPort(listener.Addr().String())
	return port
}

// wantGivenUp fails when work, which gets a time limit of 100 ms, takes much longer.
func wantGivenUp(t *testing.T, work func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	begun := time.Now()
	done := make(chan error, 1)
	go func() { done <- work(ctx) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("the error is %v, want %v", err, context.DeadlineExceeded)
		}
		if took := time.Since(begun); took > stopWait+time.Second {
			t.Errorf("it took %s", took)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it still waits after 5 s")
	}
}

func TestPostgresGivesUpAConnectionWithoutAnAnswer(t *testing.T) {
	t.Cleanup(ResetPools)
	pool := sharedPool("postgres", "host=127.0.0.1 user=x dbname=x sslmode=disable port="+silentServer(t))
	wantGivenUp(t, pool.PingContext)
	wantGivenUp(t, func(ctx context.Context) error { _, err := pool.ExecContext(ctx, `SELECT 1`); return err })
}

func TestPostgresHasAtMostSoManyConnections(t *testing.T) {
	t.Cleanup(ResetPools)
	if got := sharedPool("postgres", "host=127.0.0.1").Stats().MaxOpenConnections; got != maxPostgresConns {
		t.Errorf("the most connections = %d, want %d", got, maxPostgresConns)
	}
}

// link is a network to the database that can stop answering.
type link struct {
	port    string
	mutex   sync.Mutex
	isSlow  bool
	release chan struct{}
}

func (link *link) hang() {
	link.mutex.Lock()
	defer link.mutex.Unlock()
	link.isSlow = true
}

func (link *link) copy(to, from net.Conn) {
	defer to.Close()
	buffer := make([]byte, 32*1024)
	for {
		count, err := from.Read(buffer)
		link.mutex.Lock()
		isSlow := link.isSlow
		link.mutex.Unlock()
		if isSlow {
			<-link.release
			return
		}
		if _, writeErr := to.Write(buffer[:count]); err != nil || writeErr != nil {
			return
		}
	}
}

// linkedPool is a pool whose connections go through a link. It needs the
// database in GOING_TEST_POSTGRES, with a host and a port in it.
func linkedPool(t *testing.T) (*sql.DB, *link) {
	postgresPool(t, "")
	connectionString := os.Getenv("GOING_TEST_POSTGRES")
	host, port := regexp.MustCompile(`host=(\S+)`).FindStringSubmatch(connectionString), regexp.MustCompile(`port=(\d+)`).FindStringSubmatch(connectionString)
	if host == nil || port == nil {
		t.Skip("GOING_TEST_POSTGRES has no host= and port=")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	between := &link{release: make(chan struct{})}
	t.Cleanup(func() { close(between.release); _ = listener.Close() })
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", net.JoinHostPort(host[1], port[1]))
			if err != nil {
				_ = client.Close()
				continue
			}
			go between.copy(server, client)
			go between.copy(client, server)
		}
	}()
	_, between.port, _ = net.SplitHostPort(listener.Addr().String())
	pool := sharedPool("postgres", regexp.MustCompile(`port=\d+`).ReplaceAllString(
		regexp.MustCompile(`host=\S+`).ReplaceAllString(connectionString, "host=127.0.0.1"), "port="+between.port))
	return pool, between
}

func TestPostgresGivesUpADatabaseThatHangs(t *testing.T) {
	for name, work := range map[string]func(context.Context, *sql.DB) error{
		"a query": func(ctx context.Context, pool *sql.DB) error {
			var size int
			return pool.QueryRowContext(ctx, sizeOf, "one").Scan(&size)
		},
		"a query without values": func(ctx context.Context, pool *sql.DB) error {
			_, err := pool.ExecContext(ctx, `SELECT 1`)
			return err
		},
		"a transaction": func(ctx context.Context, pool *sql.DB) error {
			tx, err := pool.BeginTx(ctx, nil)
			if err == nil {
				defer tx.Rollback()
			}
			return err
		},
	} {
		for _, times := range []int{0, 1, 3} { // a new connection, one query before, and prepared
			t.Run(name, func(t *testing.T) {
				pool, between := linkedPool(t)
				for range times {
					wantSize(t, pool, "one", "1")
				}
				between.hang()
				wantGivenUp(t, func(ctx context.Context) error { return work(ctx, pool) })
				if used := pool.Stats().InUse; used != 0 {
					t.Errorf("%d connections are still in use", used)
				}
			})
		}
	}
}

func TestPostgresGivesUpACommitThatHangs(t *testing.T) {
	pool, between := linkedPool(t)
	wantGivenUp(t, func(ctx context.Context) error {
		tx, err := pool.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		run(t, tx, `UPDATE statement_test SET size = 5`)
		between.hang()
		return tx.Commit()
	})
}

func TestPostgresGivesUpRowsThatStop(t *testing.T) {
	pool, between := linkedPool(t)
	wantGivenUp(t, func(ctx context.Context) error {
		rows, err := pool.QueryContext(ctx, `SELECT n, repeat('x', 1000) FROM generate_series(1, 100000) n`)
		if err != nil {
			return err
		}
		defer rows.Close()
		between.hang()
		for rows.Next() {
		}
		return rows.Err()
	})
}

// A transaction that goes on after one of its queries was given up must not be
// committed, and the pool must still work.
func TestPostgresDoesNotCommitAfterAQueryWasGivenUp(t *testing.T) {
	pool := postgresPool(t, "")
	tx, err := pool.Begin()
	if err != nil {
		t.Fatal(err)
	}
	run(t, tx, `UPDATE statement_test SET size = 7`)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := tx.ExecContext(ctx, `SELECT pg_sleep(5)`); err == nil {
		t.Fatal("the query wasn't given up")
	}
	if err := tx.Commit(); err == nil {
		t.Error("the transaction was committed")
	}
	wantSize(t, pool, "one", "1")
}

func TestPostgresAnswersAfterItWasGivenUp(t *testing.T) {
	pool := postgresPool(t, "")
	for range 30 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
		begun := time.Now()
		if _, err := pool.ExecContext(ctx, `SELECT pg_sleep($1)`, 5); err == nil {
			t.Error("the query wasn't given up")
		}
		cancel()
		if took := time.Since(begun); took > stopWait-100*time.Millisecond {
			t.Errorf("the database said that it stopped, but it took %s", took)
		}
		wantSize(t, pool, "one", "1")
	}
}
