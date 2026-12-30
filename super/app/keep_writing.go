package app

import (
	"bufio"
	"net"
	"net/http"
	"time"
)

// keepWriting lets an answer take as long as it needs while the client takes it:
// every part of it gets timeout, instead of the whole answer. The server's own
// WriteTimeout runs from the start of the request, so it cuts off a large
// download on a slow connection, and a stream of events. A client that stops
// reading is still cut off.
func keepWriting(next http.Handler, timeout time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&steadyWriter{ResponseWriter: w, timeout: timeout}, r)
	})
}

// steadyWriter moves the connection's deadlines ahead as it writes.
type steadyWriter struct {
	http.ResponseWriter
	timeout  time.Duration
	extended time.Time // when the deadlines were last moved
	own      bool      // the handler has set a deadline itself, which stands
}

// partSize is how much is written before the deadline is moved again, so a
// large answer given to Write at once isn't cut off either.
const partSize = 64 << 10

func (writer *steadyWriter) Write(data []byte) (int, error) {
	written := 0
	for {
		writer.extend()
		part := data[written:min(written+partSize, len(data))]
		count, err := writer.ResponseWriter.Write(part)
		written += count
		if err != nil || written >= len(data) {
			return written, err
		}
	}
}

// extend gives the client timeout from now. The deadline for reading moves too:
// on HTTP/1.1 the server listens for a client that hangs up while the handler
// runs, and it would take the end of ReadTimeout for that and cancel the
// request's context, which a download may be reading its file with.
func (writer *steadyWriter) extend() {
	now := time.Now()
	if writer.own || now.Sub(writer.extended) < writer.timeout/20 {
		return
	}
	writer.extended = now
	controller := http.NewResponseController(writer.ResponseWriter)
	_ = controller.SetWriteDeadline(now.Add(writer.timeout))
	_ = controller.SetReadDeadline(now.Add(writer.timeout))
}

// SetWriteDeadline is for http.ResponseController: a handler that sets the
// deadline itself decides it from then on.
func (writer *steadyWriter) SetWriteDeadline(deadline time.Time) error {
	writer.own = true
	return http.NewResponseController(writer.ResponseWriter).SetWriteDeadline(deadline)
}

// FlushError and Flush send what is written so far.
func (writer *steadyWriter) FlushError() error {
	writer.extend()
	return http.NewResponseController(writer.ResponseWriter).Flush()
}

func (writer *steadyWriter) Flush() { _ = writer.FlushError() }

// Hijack hands over the connection, for websockets.
func (writer *steadyWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(writer.ResponseWriter).Hijack()
}

// Unwrap is for http.ResponseController.
func (writer *steadyWriter) Unwrap() http.ResponseWriter { return writer.ResponseWriter }
