package customrouter

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/request"
	"github.com/nicklasjeppesen/going_internal/super/route"
)

// postController has every resource action but Destroy.
type postController struct{}

func (controller *postController) Index(r request.Requestbase)  { r.W.Write([]byte("index")) }
func (controller *postController) Create(r request.Requestbase) { r.W.Write([]byte("create")) }
func (controller *postController) Store(r request.Requestbase)  { r.W.Write([]byte("store")) }
func (controller *postController) Show(workspaceID, postID string, r request.Requestbase) {
	r.W.Write([]byte("show " + workspaceID + " " + postID))
}
func (controller *postController) Edit(workspaceID, postID string, r request.Requestbase) {
	r.W.Write([]byte("edit " + postID))
}
func (controller *postController) Update(workspaceID, postID string, r request.Requestbase) {
	r.W.Write([]byte("update " + postID))
}

func resetRoutes(t *testing.T) {
	t.Helper()
	route.Reset()
	t.Cleanup(route.Reset)
}

func do(mux *http.ServeMux, method, path string) (int, string) {
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(method, path, nil))
	return recorder.Code, recorder.Body.String()
}

func TestResourceDefaults(t *testing.T) {
	resetRoutes(t)
	root := NewMyRouter()
	root.Group("/workspace/{workspace}").Resource("/posts", &postController{}).Name("posts")

	want := []route.Info{
		{Name: "posts.index", Method: "GET", Path: "/workspace/{workspace}/posts"},
		{Name: "posts.store", Method: "POST", Path: "/workspace/{workspace}/posts"},
		{Name: "posts.create", Method: "GET", Path: "/workspace/{workspace}/posts/new"},
		{Name: "posts.show", Method: "GET", Path: "/workspace/{workspace}/posts/{id}"},
		{Name: "posts.update", Method: "PUT", Path: "/workspace/{workspace}/posts/{id}"},
		{Name: "posts.edit", Method: "GET", Path: "/workspace/{workspace}/posts/{id}/edit"},
	}
	if got := root.Routes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Routes() =\n%v\nwant\n%v", got, want)
	}

	mux := http.NewServeMux()
	root.RegisterRoutes(mux)
	for _, testCase := range []struct{ method, path, body string }{
		{"GET", "/workspace/1/posts", "index"},
		{"GET", "/workspace/1/posts/new", "create"},
		{"POST", "/workspace/1/posts", "store"},
		{"GET", "/workspace/1/posts/4", "show 1 4"},
		{"GET", "/workspace/1/posts/4/edit", "edit 4"},
		{"PUT", "/workspace/1/posts/4", "update 4"},
	} {
		if code, body := do(mux, testCase.method, testCase.path); code != 200 || body != testCase.body {
			t.Errorf("%s %s = %d %q, want %q", testCase.method, testCase.path, code, body, testCase.body)
		}
	}
	if code, _ := do(mux, "DELETE", "/workspace/1/posts/4"); code != http.StatusMethodNotAllowed {
		t.Errorf("DELETE without a Destroy method: %d", code)
	}
	if generated := route.MustURL("posts.edit", 1, 4); generated != "/workspace/1/posts/4/edit" {
		t.Errorf("posts.edit = %q", generated)
	}
	if _, err := route.URL("posts.destroy", 1, 4); err == nil {
		t.Error("posts.destroy must not exist")
	}
}

func TestResourceDanishSegmentsAndOnly(t *testing.T) {
	resetRoutes(t)
	root := NewMyRouter()
	resource := root.Group("/w/{ws}").Resource("/opslag", &postController{}).
		Name("board").
		Param("post").
		Segments("ny", "rediger").
		Action(ActionUpdate, "post", "").
		Except(ActionStore)

	if path := resource.Path(ActionEdit); path != "/w/{ws}/opslag/{post}/rediger" {
		t.Errorf("edit path %q", path)
	}
	if path := resource.Path(ActionStore); path != "" {
		t.Errorf("store is left out, got %q", path)
	}
	names := root.RouteNames()
	want := map[string]int{"board.index": 1, "board.create": 1, "board.show": 2, "board.edit": 2, "board.update": 2}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("RouteNames() = %v, want %v", names, want)
	}

	mux := http.NewServeMux()
	root.RegisterRoutes(mux)
	if code, body := do(mux, "POST", "/w/1/opslag/7"); code != 200 || body != "update 7" {
		t.Errorf("POST /w/1/opslag/7 = %d %q", code, body)
	}
	if code, body := do(mux, "GET", "/w/1/opslag/ny"); body != "create" {
		t.Errorf("GET /opslag/ny = %d %q", code, body)
	}
	if code, _ := do(mux, "POST", "/w/1/opslag"); code != http.StatusMethodNotAllowed {
		t.Errorf("POST /opslag (Store left out) = %d", code)
	}
	if generated := route.MustURL("board.update", map[string]any{"ws": 1, "post": 7}); generated != "/w/1/opslag/7" {
		t.Errorf("board.update = %q", generated)
	}
}

func TestResourceNeedsActions(t *testing.T) {
	defer func() {
		if recovered := recover(); recovered == nil || !strings.Contains(recovered.(string), "none of the methods") {
			t.Fatalf("want a panic, got %v", recovered)
		}
	}()
	NewMyRouter().Resource("/x", &struct{}{})
}

func TestGetURLAndDuplicateNames(t *testing.T) {
	resetRoutes(t)
	root := NewMyRouter()
	root.Group("/a/{x}").HandleGet("/b/{y}", ok).Name("ab")
	root.RegisterRoutes(http.NewServeMux())

	if generated := root.GetURL("ab", 1, 2); generated != "/a/1/b/2" {
		t.Fatalf("GetURL = %q", generated)
	}
	if generated := root.GetURL("ab", 1); generated != "" {
		t.Fatalf("GetURL with a value missing = %q", generated)
	}
	if infos := route.List(); len(infos) != 1 || infos[0] != (route.Info{Name: "ab", Method: "GET", Path: "/a/{x}/b/{y}"}) {
		t.Fatalf("route.List() = %v", infos)
	}

	// Building the same router again is fine: the same name for the same route.
	rebuilt := NewMyRouter()
	rebuilt.Group("/a/{x}").HandleGet("/b/{y}", ok).Name("ab")

	defer func() {
		if recovered := recover(); recovered == nil || !strings.Contains(recovered.(string), `"ab"`) {
			t.Fatalf("duplicate name: want a panic at Name, got %v", recovered)
		}
	}()
	NewMyRouter().HandleGet("/other", ok).Name("ab")
}

// A controller that embeds BaseController can make URLs itself.
func TestBaseControllerRoute(t *testing.T) {
	resetRoutes(t)
	route.Register("posts.show", "GET", "/workspace/{workspace}/opslag/{id}")

	type commentController struct{ BaseController }
	controller := &commentController{}

	if generated := controller.Route("posts.show", 1, 4).Fragment("kommentar-7").String(); generated != "/workspace/1/opslag/4#kommentar-7" {
		t.Fatalf("Route = %q", generated)
	}
	if _, err := controller.Route("posts.show", 1).URL(); err == nil {
		t.Fatal("a value missing must fail")
	}
}

// A route can be named after more routes were added (the slice behind the
// returned pointer has moved by then), and its URL works before
// RegisterRoutes.
func TestNameAfterMoreRoutesAndBeforeRegister(t *testing.T) {
	resetRoutes(t)
	root := NewMyRouter()
	first := root.HandleGet("/first/{id}", ok)
	for index := 0; index < 100; index++ {
		root.HandleGet("/filler/"+strconv.Itoa(index), ok)
	}
	first.Name("first").MaxBody(1 << 20)

	if generated, err := route.URL("first", 3); err != nil || generated != "/first/3" {
		t.Fatalf("URL before RegisterRoutes = %q, %v", generated, err)
	}
	if registered := root.Handlers[0]; registered.name != "first" || registered.maxBody != 1<<20 {
		t.Fatalf("the stored route did not change: name %q, maxBody %d", registered.name, registered.maxBody)
	}
}

// Building a router with a configured Resource twice in one process (as tests
// do) works, renaming frees the old names, and two resources with the same
// name still panic.
func TestResourceRebuildRenameAndConflict(t *testing.T) {
	resetRoutes(t)
	build := func() *Resource {
		return NewMyRouter().Group("/w/{ws}").Resource("/opslag", &postController{}).
			Name("board").Segments("ny", "rediger")
	}
	build()
	resource := build() // used to collide: board.create was /w/{ws}/opslag/new for a moment
	if path, _ := route.Lookup("board.create"); path != "/w/{ws}/opslag/ny" {
		t.Fatalf("board.create = %q", path)
	}

	resource.Name("posts")
	if _, found := route.Lookup("board.show"); found {
		t.Fatal("the old name board.show is still registered")
	}
	resource.Except(ActionEdit)
	if _, found := route.Lookup("posts.edit"); found {
		t.Fatal("posts.edit is left out but still registered")
	}

	defer func() {
		if recovered := recover(); recovered == nil || !strings.Contains(recovered.(string), `"posts.index"`) {
			t.Fatalf("two resources named posts: want a panic, got %v", recovered)
		}
	}()
	NewMyRouter().Resource("/other", &postController{}).Name("posts")
}
