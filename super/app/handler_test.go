package app

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/nicklasjeppesen/going_internal/super/customrouter"
	"github.com/nicklasjeppesen/going_internal/super/middleware"
	"github.com/nicklasjeppesen/going_internal/super/request"
)

const frontend = "https://frontend.example"

func allowFrontend(next request.Handler) request.Handler {
	return middleware.Cors(next, []string{frontend})
}

// preflight asks, as a browser does, whether the frontend may send method to
// address.
func preflight(handler http.Handler, method, address string) *httptest.ResponseRecorder {
	question := httptest.NewRequest(http.MethodOptions, address, nil)
	question.Header.Set("Origin", frontend)
	question.Header.Set("Access-Control-Request-Method", method)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, question)
	return recorder
}

// A browser's question before a request from another site was answered 405, as
// there is no OPTIONS route, so middleware.Cors never saw it.
func TestPreflightReachesCors(t *testing.T) {
	ran := 0
	action := func(req *request.Requestbase) { ran++ }

	router := customrouter.NewMyRouter()
	api := router.Group("/api").Middleware(allowFrontend)
	api.HandlePut("/posts/{id}", action)
	api.HandlePost("/{kind}/new", action) // overlaps /posts/{id}, which is fine for two methods
	router.HandleDelete("/closed/{id}", action)
	router.HandleOptions("/own", func(req *request.Requestbase) { req.W.WriteHeader(http.StatusTeapot) })
	router.HandlePost("/own", action)
	mux := http.NewServeMux()
	router.RegisterRoutes(mux)
	handler := App{Router: mux}.handler(time.Minute)

	for _, testCase := range []struct {
		method, address string
		status          int
		allowed         bool
	}{
		{"PUT", "/api/posts/4", http.StatusOK, true},
		{"POST", "/api/posts/new", http.StatusOK, true},
		{"PUT", "/api/posts/new", http.StatusOK, true},
		{"DELETE", "/api/posts/4", http.StatusMethodNotAllowed, false}, // no such route
		{"DELETE", "/closed/4", http.StatusMethodNotAllowed, false},    // no Cors on it
		{"POST", "/own", http.StatusTeapot, false},                     // the app's own OPTIONS route
		{"POST", "/missing", http.StatusNotFound, false},
	} {
		answer := preflight(handler, testCase.method, testCase.address)
		allowed := answer.Header().Get("Access-Control-Allow-Origin") == frontend
		if answer.Code != testCase.status || allowed != testCase.allowed {
			t.Errorf("%s %s: %d, allowed %v; want %d, %v", testCase.method, testCase.address, answer.Code, allowed, testCase.status, testCase.allowed)
		}
	}
	if ran != 0 {
		t.Errorf("the question ran the route's handler %d time(s)", ran)
	}

	plain := httptest.NewRecorder()
	handler.ServeHTTP(plain, httptest.NewRequest(http.MethodOptions, "/api/posts/4", nil))
	if plain.Code != http.StatusMethodNotAllowed || ran != 0 {
		t.Errorf("an OPTIONS request that isn't from another site: %d, want 405", plain.Code)
	}
}

// shortTimeout stands for the server's 60 and 120 seconds.
const shortTimeout = 600 * time.Millisecond

// overTLS runs the test against the app's handler on a server with short
// timeouts, over HTTP/1.1 and HTTP/2, which cut a slow request off in ways of
// their own.
func overTLS(t *testing.T, router *customrouter.MyRouter, test func(t *testing.T, client *http.Client, address string)) {
	mux := http.NewServeMux()
	router.RegisterRoutes(mux)
	for _, protocol := range []string{"HTTP/1.1", "HTTP/2.0"} {
		t.Run(protocol, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewUnstartedServer(App{Router: mux}.handler(shortTimeout))
			server.EnableHTTP2 = protocol == "HTTP/2.0"
			server.Config.ReadTimeout = shortTimeout
			server.Config.WriteTimeout = shortTimeout
			server.StartTLS()
			defer server.Close()
			if !server.EnableHTTP2 {
				server.Client().Transport.(*http.Transport).TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
			}

			first, err := server.Client().Get(server.URL + "/missing")
			if err != nil {
				t.Fatal(err)
			}
			first.Body.Close()
			if first.Proto != protocol {
				t.Fatalf("the server speaks %s", first.Proto)
			}
			test(t, server.Client(), server.URL)
		})
	}
}

// An answer that took longer than WriteTimeout was cut off, though the client
// was still taking it.
func TestLongDownloads(t *testing.T) {
	t.Parallel()
	large := bytes.Repeat([]byte("0123456789abcdef"), 1<<20) // 16 MB
	streamed := make(chan error, 2)

	router := customrouter.NewMyRouter()
	router.HandleGet("/stream", func(req *request.Requestbase) { // a part now and then, like server-sent events
		for range 12 {
			time.Sleep(shortTimeout / 4)
			io.WriteString(req.W, "part\n")
			req.W.(http.Flusher).Flush()
		}
		streamed <- req.R.Context().Err()
	})
	router.HandleGet("/large", func(req *request.Requestbase) { req.W.Write(large) })

	overTLS(t, router, func(t *testing.T, client *http.Client, address string) {
		answer, err := client.Get(address + "/stream")
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(answer.Body)
		answer.Body.Close()
		if err != nil || strings.Count(string(body), "part\n") != 12 {
			t.Errorf("stream: got %d of 12 parts, %v", strings.Count(string(body), "part\n"), err)
		}
		if err := <-streamed; err != nil {
			t.Errorf("stream: the request's context ended while it was sent: %v", err)
		}

		answer, err = client.Get(address + "/large")
		if err != nil {
			t.Fatal(err)
		}
		defer answer.Body.Close()
		received, start := 0, time.Now()
		part := make([]byte, 1<<20)
		for { // 1 MB at a time on a slow connection
			count, err := io.ReadFull(answer.Body, part)
			received += count
			if err != nil {
				if err != io.EOF && !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Errorf("large: %v", err)
				}
				break
			}
			time.Sleep(shortTimeout / 5)
		}
		if received != len(large) || time.Since(start) < 2*shortTimeout {
			t.Errorf("large: got %d of %d bytes in %s", received, len(large), time.Since(start))
		}
	})
}

// A client that stops reading must not hold the connection forever.
func TestClientThatStopsReadingIsCutOff(t *testing.T) {
	t.Parallel()
	stopped := make(chan error, 1)
	router := customrouter.NewMyRouter()
	router.HandleGet("/endless", func(req *request.Requestbase) {
		part := make([]byte, 1<<20)
		for {
			if _, err := req.W.Write(part); err != nil {
				stopped <- err
				return
			}
		}
	})

	overTLS(t, router, func(t *testing.T, client *http.Client, address string) {
		answer, err := client.Get(address + "/endless")
		if err != nil {
			t.Fatal(err)
		}
		defer answer.Body.Close()
		select {
		case <-stopped:
		case <-time.After(20 * shortTimeout):
			t.Error("the handler still writes to a client that doesn't read")
		}
	})
}

// slowBody is a body that takes longer to send than both timeouts.
type slowBody struct{ parts int }

func (body *slowBody) Read(data []byte) (int, error) {
	if body.parts == 0 {
		return 0, io.EOF
	}
	body.parts--
	time.Sleep(shortTimeout / 4)
	return copy(data, "x"), nil
}

// MaxBody gave an upload 15 minutes to arrive, but its answer was lost when it
// took more than WriteTimeout.
func TestLongUploadGetsItsAnswer(t *testing.T) {
	t.Parallel()
	router := customrouter.NewMyRouter()
	router.HandlePost("/files", func(req *request.Requestbase) {
		body, err := io.ReadAll(req.R.Body)
		if err != nil {
			http.Error(req.W, err.Error(), http.StatusBadRequest)
			return
		}
		req.W.Write(body)
	}).MaxBody(1 << 20)

	overTLS(t, router, func(t *testing.T, client *http.Client, address string) {
		answer, err := client.Post(address+"/files", "application/octet-stream", &slowBody{parts: 10})
		if err != nil {
			t.Fatal(err)
		}
		defer answer.Body.Close()
		if body, err := io.ReadAll(answer.Body); err != nil || string(body) != "xxxxxxxxxx" {
			t.Errorf("%d %q %v", answer.StatusCode, body, err)
		}
	})
}

// A handler that sets the deadline itself keeps it, and websockets can take the
// connection over.
func TestHandlerDecidesItsOwnDeadline(t *testing.T) {
	inner := &recordingWriter{ResponseWriter: httptest.NewRecorder()}
	writer := &steadyWriter{ResponseWriter: inner, timeout: time.Hour}
	writer.Write([]byte("a"))
	if len(inner.deadlines) != 1 {
		t.Fatalf("%d deadlines after a write, want 1", len(inner.deadlines))
	}
	if err := http.NewResponseController(writer).SetWriteDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	writer.extended = time.Time{}
	writer.Write([]byte("b"))
	if len(inner.deadlines) != 2 || !inner.deadlines[1].IsZero() {
		t.Fatalf("the handler's own deadline was changed: %v", inner.deadlines)
	}
	if _, isHijacker := any(writer).(http.Hijacker); !isHijacker {
		t.Fatal("a websocket needs an http.Hijacker")
	}
}

// A websocket goes through the same handler, and lives longer than the timeouts.
func TestWebsocketThroughTheHandler(t *testing.T) {
	t.Parallel()
	router := customrouter.NewMyRouter()
	router.Get("/ws", func(w http.ResponseWriter, r *http.Request) {
		connection, err := new(websocket.Upgrader).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer connection.Close()
		for {
			kind, message, err := connection.ReadMessage()
			if err != nil {
				return
			}
			connection.WriteMessage(kind, append([]byte("echo "), message...))
		}
	})
	mux := http.NewServeMux()
	router.RegisterRoutes(mux)
	server := httptest.NewUnstartedServer(App{Router: mux}.handler(shortTimeout))
	server.Config.ReadTimeout, server.Config.WriteTimeout = shortTimeout, shortTimeout
	server.Start()
	defer server.Close()

	connection, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	for range 2 {
		if err := connection.WriteMessage(websocket.TextMessage, []byte("hej")); err != nil {
			t.Fatal(err)
		}
		if _, message, err := connection.ReadMessage(); err != nil || string(message) != "echo hej" {
			t.Fatalf("got %q %v", message, err)
		}
		time.Sleep(shortTimeout + shortTimeout/2)
	}
}

type recordingWriter struct {
	http.ResponseWriter
	deadlines []time.Time
}

func (writer *recordingWriter) SetWriteDeadline(deadline time.Time) error {
	writer.deadlines = append(writer.deadlines, deadline)
	return nil
}
