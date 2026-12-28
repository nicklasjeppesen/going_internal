package socket

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/nicklasjeppesen/going_internal/super/channels"
)

// A panic that nothing recovers stops the whole test run, as it stops the app.

// panickingHub panics when it is told to, in each of the methods an app writes.
type panickingHub struct{ BaseHub }

func (hub *panickingHub) RegisterRoutes() {
	hub.On("join", func(_ []string, client *Client) error {
		hub.AddClient(client)
		return client.SendMessage("joined")
	})
	hub.On("panic", func([]string, *Client) error { panic("boom") })
	hub.On("fail", func([]string, *Client) error { return errors.New("no such order") })
	hub.On("panic when closed", func(_ []string, client *Client) error {
		client.SetProperty("panic when closed", "yes")
		return nil
	})
	hub.On("tell everyone", func(_ []string, client *Client) error {
		client.GetManager().Broadcast("told")
		return nil
	})
}

func (hub *panickingHub) CancelConnection(client *Client) {
	if _, ok := client.GetProperty("panic when closed"); ok {
		panic("boom")
	}
}

func (hub *panickingHub) AppReceiver(message channels.Socket) {
	if message.Message == "panic" {
		panic("boom")
	}
	hub.SendToUser("", message.Message)
}

// lockedBuffer can be written from the connections and read by the test.
type lockedBuffer struct {
	sync.Mutex
	bytes.Buffer
}

func (buffer *lockedBuffer) Write(line []byte) (int, error) {
	buffer.Lock()
	defer buffer.Unlock()
	return buffer.Buffer.Write(line)
}

func (buffer *lockedBuffer) text() string {
	buffer.Lock()
	defer buffer.Unlock()
	return buffer.Buffer.String()
}

// captureLog returns what is logged from now on and until the test ends.
func captureLog(t *testing.T) *lockedBuffer {
	logged := &lockedBuffer{}
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logged, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	return logged
}

// wantLogged fails unless everything in want was logged, and where it panicked.
func wantLogged(t *testing.T, logged *lockedBuffer, want ...string) {
	t.Helper()
	text := logged.text()
	for _, part := range append(want, "error=boom", "panic_test.go") {
		if !strings.Contains(text, part) {
			t.Errorf("%q isn't in the log:\n%s", part, text)
		}
	}
}

// panickingServer serves a panickingHub on /ws.
func panickingServer(t *testing.T) (*panickingHub, *Manager, *httptest.Server) {
	hub, router, mux := &panickingHub{}, NewSocketRouter(), http.NewServeMux()
	router.MapHub("/ws", hub)
	router.Webrouter.RegisterRoutes(mux)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return hub, router.Manager, server
}

// browser is the other end of a connection.
type browser struct {
	*testing.T
	connection *websocket.Conn
}

// connect opens a connection that has joined the hub.
func connect(t *testing.T, server *httptest.Server) browser {
	t.Helper()
	address := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
	connection, _, err := websocket.DefaultDialer.Dial(address, http.Header{"Origin": {server.URL}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	visitor := browser{t, connection}
	visitor.send("join")
	visitor.wantEvent("joined")
	return visitor
}

func (visitor browser) send(command string) {
	visitor.Helper()
	if err := visitor.connection.WriteJSON(Event{Type: command, Payload: []byte(`[]`)}); err != nil {
		visitor.Fatal(err)
	}
}

func (visitor browser) wantEvent(want string) {
	visitor.Helper()
	visitor.connection.SetReadDeadline(time.Now().Add(5 * time.Second))
	var event Event
	if err := visitor.connection.ReadJSON(&event); err != nil {
		visitor.Fatalf("waiting for %q: %v", want, err)
	}
	if event.Type != want {
		visitor.Fatalf("event = %q, want %q", event.Type, want)
	}
}

func TestPanicInAHandler(t *testing.T) {
	logged := captureLog(t)
	_, _, server := panickingServer(t)
	panicking, other := connect(t, server), connect(t, server)

	panicking.send("panic")

	// Its own connection is still open and is still read from.
	panicking.send("tell everyone")
	panicking.wantEvent("told")
	other.wantEvent("told")
	other.send("tell everyone")
	panicking.wantEvent("told")
	other.wantEvent("told")
	connect(t, server)
	wantLogged(t, logged, "websocket handler panicked", "hub=/ws", "event=panic", "client=")
}

func TestErrorFromAHandlerIsLogged(t *testing.T) {
	logged := captureLog(t)
	_, _, server := panickingServer(t)
	visitor := connect(t, server)

	visitor.send("fail")
	visitor.send("unknown" + strings.Repeat("x", 10_000))
	visitor.send("tell everyone")
	visitor.wantEvent("told") // the connection is still open

	text := logged.text()
	for _, want := range []string{
		`level=ERROR msg="websocket handler failed" hub=/ws event=fail client=`,
		`error="no such order"`,
		`level=WARN msg="websocket handler failed" hub=/ws event=unknownxxx`,
		`error="` + ErrEventNotSupported.Error() + `"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("%q isn't in the log:\n%s", want, text)
		}
	}
	// The browser chooses the event, so it must not be able to fill the log.
	if len(text) > 2_000 {
		t.Errorf("%d bytes were logged", len(text))
	}
}

// The client must still be removed everywhere when CancelConnection panics.
func TestPanicInCancelConnection(t *testing.T) {
	logged := captureLog(t)
	hub, manager, server := panickingServer(t)
	panicking, other := connect(t, server), connect(t, server)

	panicking.send("panic when closed")
	panicking.connection.Close()

	connections := func() (inManager, inHub int) {
		manager.RLock()
		defer manager.RUnlock()
		return len(manager.clients), len(hub.ClientsFor(""))
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		inManager, inHub := connections()
		if inManager == 1 && inHub == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d clients in the manager and %d in the hub, want 1 in each", inManager, inHub)
		}
	}
	other.send("tell everyone")
	other.wantEvent("told")
	wantLogged(t, logged, "websocket CancelConnection panicked", "hub=/ws", "client=")
}

// appMessages is shared, because GetAppMessages never stops: a second manager
// would take some of the messages from the first when tests run again.
var appMessages = sync.OnceValue(func() *Manager {
	manager := NewManager()
	manager.GetAppMessages()
	return manager
})

func TestPanicInAppReceiver(t *testing.T) {
	logged := captureLog(t)
	hub, _, server := panickingServer(t)
	visitor := connect(t, server)
	appMessages().AllHubs["/ws"] = hub

	provider := channels.WebSocketMessageProvider{}
	provider.SendMessageToSocket(channels.Socket{URL: "/ws", Message: "panic"})
	provider.SendMessageToSocket(channels.Socket{URL: "/ws", Message: "from the app"})

	visitor.wantEvent("from the app")
	wantLogged(t, logged, "websocket AppReceiver panicked", "hub=/ws")
}
