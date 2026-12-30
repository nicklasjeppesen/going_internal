package request

import (
	"context"
	"io"
	"math"
	"net/http"
)

// limitedBody caps how much of a request body can be read. The cap is applied
// on the first Read, so a route can still raise it (SetBodyLimit) before the
// body is read — e.g. for file uploads.
type limitedBody struct {
	src    io.ReadCloser
	w      http.ResponseWriter
	limit  int64
	reader io.ReadCloser
	err    error // why the body couldn't be read to its end
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.reader == nil {
		b.reader = http.MaxBytesReader(b.w, b.src, b.limit)
	}
	count, err := b.reader.Read(p)
	if err != nil && err != io.EOF {
		b.err = err
	}
	return count, err
}

func (b *limitedBody) Close() error { return b.src.Close() }

type bodyLimitKey struct{}

// LimitBody caps the request body at limit bytes; reading more fails with
// "http: request body too large". Returns the request to pass on.
func LimitBody(w http.ResponseWriter, r *http.Request, limit int64) *http.Request {
	if r.Body == nil || r.Body == http.NoBody {
		return r
	}
	body := &limitedBody{src: r.Body, w: w, limit: limit}
	// net/http reads at most 10 MB of a form that isn't multipart, unless the body
	// is a MaxBytesReader. This one never stops anything: limitedBody does.
	r.Body = http.MaxBytesReader(w, body, math.MaxInt64)
	return r.WithContext(context.WithValue(r.Context(), bodyLimitKey{}, body))
}

// bodyError is the error reading the body of this request has given, or nil.
func bodyError(r *http.Request) error {
	if body, ok := r.Context().Value(bodyLimitKey{}).(*limitedBody); ok {
		return body.err
	}
	return nil
}

// SetBodyLimit changes the cap set by LimitBody for this request. It has no
// effect (and returns false) once reading of the body has started.
func SetBodyLimit(r *http.Request, limit int64) bool {
	body, ok := r.Context().Value(bodyLimitKey{}).(*limitedBody)
	if !ok || body.reader != nil {
		return false
	}
	body.limit = limit
	return true
}
