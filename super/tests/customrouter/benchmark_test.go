package customrouter

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/customrouter"
	"github.com/nicklasjeppesen/going_internal/super/request"
)

type benchmarkForm struct {
	Title string   `form:"title" json:"title"`
	Price int      `form:"price" json:"price"`
	Tags  []string `form:"tags" json:"tags"`
}

type benchmarkController struct{ customrouter.BaseController }

func (*benchmarkController) Show(_ request.Requestbase, id int64) Result { return nil }
func (*benchmarkController) Store(request.RequestBodybase[benchmarkForm]) Result {
	return nil
}

type benchmarkLoaderController struct {
	customrouter.BaseController
	notifier notifier
	store    *store
}

func (controller *benchmarkLoaderController) Loader(notifier notifier, store *store) {
	controller.notifier, controller.store = notifier, store
	controller.AddBeforeAction(func(request.Requestbase) bool { return true })
}

func (*benchmarkLoaderController) Show(_ request.Requestbase, id int64) Result { return nil }

type silentWriter struct{ header http.Header }

func (writer *silentWriter) Header() http.Header            { return writer.header }
func (writer *silentWriter) Write(data []byte) (int, error) { return len(data), nil }
func (writer *silentWriter) WriteHeader(int)                {}

// BenchmarkRequest is what the router itself costs for a request: everything
// from the http.ServeMux to an action that does nothing.
//
//	go test ./super/tests/customrouter -run XXX -bench Request -benchmem
func BenchmarkRequest(b *testing.B) {
	container := customrouter.NewContainer().
		Register(func() *store { return &store{} }).
		Register(func(store *store) repository { return todoRepository{store} }).
		Register(func(repository repository) notifier { return pushNotifier{repository} })
	router := customrouter.NewMyRouter().UseContainer(container)
	router.HandleGet("/raw/{id}", func(*request.Requestbase) {})
	router.Get("/func/{id}", func(_ request.Requestbase, id int64) Result { return nil })
	router.Get("/controller/{id}", new(benchmarkController), "Show")
	router.Get("/loader/{id}", new(benchmarkLoaderController), "Show")
	router.Post("/form", new(benchmarkController), "Store")
	mux := http.NewServeMux()
	router.RegisterRoutes(mux)

	const form = "title=A+title&price=20&tags=a&tags=b"
	send := func(method, address string) {
		sent := &http.Request{Method: method, URL: mustParse(address), Host: "localhost", Header: http.Header{}, Body: http.NoBody}
		if method == http.MethodPost {
			sent.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			sent.Body = io.NopCloser(strings.NewReader(form))
		}
		mux.ServeHTTP(&silentWriter{http.Header{}}, sent)
	}
	for _, testCase := range []struct{ name, method, address string }{
		{"raw handler", http.MethodGet, "/raw/4"},
		{"func", http.MethodGet, "/func/4"},
		{"controller", http.MethodGet, "/controller/4"},
		{"controller with a Loader and a hook", http.MethodGet, "/loader/4"},
		{"form", http.MethodPost, "/form"},
	} {
		b.Run(testCase.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				send(testCase.method, testCase.address)
			}
		})
	}
	b.Run("controller with a Loader and a hook, on all cores", func(b *testing.B) {
		b.ReportAllocs()
		b.RunParallel(func(loop *testing.PB) {
			for loop.Next() {
				send(http.MethodGet, "/loader/4")
			}
		})
	})
}

func mustParse(address string) *url.URL {
	parsed, err := url.Parse(address)
	if err != nil {
		panic(err)
	}
	return parsed
}
