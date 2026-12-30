package route

import (
	"bytes"
	"strings"
	"testing"
)

type post struct {
	Workspace int
	ID        int
}

func (model post) RouteParams() map[string]any {
	return map[string]any{"workspace": model.Workspace, "id": model.ID}
}

type workspace struct{ ID int }

func (model workspace) RouteParams() map[string]any { return map[string]any{"workspace": model.ID} }

type keyed struct{ ID int }

func (model keyed) RouteKey() any { return model.ID }

func setup(t *testing.T) {
	t.Helper()
	Reset()
	t.Cleanup(Reset)
	for _, info := range []Info{
		{"home", "GET", "/"},
		{"posts.index", "GET", "/workspace/{workspace}/opslag"},
		{"posts.show", "GET", "/workspace/{workspace}/opslag/{id}"},
		{"files.show", "GET", "/files/{path...}"},
		{"exact", "GET", "/exact/{$}"},
	} {
		if err := Register(info.Name, info.Method, info.Path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestURL(t *testing.T) {
	setup(t)
	postID := 4
	cases := []struct {
		name   string
		params []any
		want   string
	}{
		{"home", nil, "/"},
		{"posts.show", []any{1, 4}, "/workspace/1/opslag/4"},
		{"posts.show", []any{"1", &postID}, "/workspace/1/opslag/4"},
		{"posts.show", []any{post{1, 4}}, "/workspace/1/opslag/4"},
		{"posts.show", []any{&post{1, 4}}, "/workspace/1/opslag/4"},
		{"posts.show", []any{map[string]any{"workspace": 1, "id": 4}}, "/workspace/1/opslag/4"},
		{"posts.show", []any{map[string]string{"workspace": "1", "id": "4"}}, "/workspace/1/opslag/4"},
		{"posts.show", []any{workspace{1}, map[string]int{"id": 4}}, "/workspace/1/opslag/4"},
		{"posts.show", []any{workspace{1}, post{1, 4}}, "/workspace/1/opslag/4"}, // same value twice is fine
		{"posts.show", []any{1, keyed{4}}, "/workspace/1/opslag/4"},
		{"posts.show", []any{workspace{1}, 4}, "/workspace/1/opslag/4"},
		{"posts.show", []any{workspace{1}, keyed{4}}, "/workspace/1/opslag/4"},
		{"posts.index", []any{workspace{7}}, "/workspace/7/opslag"},
		{"posts.show", []any{1, "a b/c"}, "/workspace/1/opslag/a%20b%2Fc"},
		{"files.show", []any{"a/b c/d.txt"}, "/files/a/b%20c/d.txt"},
		{"exact", nil, "/exact/"},
	}
	for _, testCase := range cases {
		got, err := URL(testCase.name, testCase.params...)
		if err != nil || got != testCase.want {
			t.Errorf("URL(%q, %v) = %q, %v; want %q", testCase.name, testCase.params, got, err, testCase.want)
		}
	}
}

func TestURLErrors(t *testing.T) {
	setup(t)
	var nilPost *post
	cases := []struct {
		name   string
		params []any
		want   string
	}{
		{"nope", nil, `no route is named "nope"`},
		{"posts.show", []any{1}, "got 1 value"},
		{"posts.show", []any{1, 2, 3}, "got 3 value"},
		{"home", []any{1}, "got 1 value"},
		{"posts.show", []any{workspace{1}}, "missing [id]; got 0"},
		{"posts.index", []any{post{1, 4}}, "[id] not in the path"},
		{"posts.show", []any{workspace{1}, post{2, 4}}, "given twice"},
		{"posts.show", []any{workspace{1}, 4, 5}, "missing [id]; got 2"},
		{"posts.show", []any{1, ""}, "{id} is empty"},
		{"posts.show", []any{1, nil}, "nil"},
		{"posts.show", []any{nilPost}, "nil"},
	}
	for _, testCase := range cases {
		got, err := URL(testCase.name, testCase.params...)
		if err == nil || !strings.Contains(err.Error(), testCase.want) {
			t.Errorf("URL(%q, %v) = %q, %v; want an error containing %q", testCase.name, testCase.params, got, err, testCase.want)
		}
	}
}

func TestMustURLPanics(t *testing.T) {
	setup(t)
	if got := MustURL("posts.show", 1, 2); got != "/workspace/1/opslag/2" {
		t.Fatalf("MustURL = %q", got)
	}
	defer func() {
		if recovered := recover(); recovered == nil || !strings.Contains(recovered.(string), "nope") {
			t.Fatalf("want a panic naming the route, got %v", recovered)
		}
	}()
	MustURL("nope")
}

func TestRegisterTwiceAndList(t *testing.T) {
	setup(t)
	if err := Register("home", "GET", "/other"); err == nil {
		t.Fatal("registering a name twice must fail")
	}
	list := List()
	if len(list) != 5 || list[0].Name != "home" || list[0].Method != "GET" {
		t.Fatalf("List() = %v", list)
	}
	if fields := list[len(list)-1].Fields(); len(fields) != 2 || fields[0] != "workspace" || fields[1] != "id" {
		t.Fatalf("Fields = %v", fields)
	}
	var output bytes.Buffer
	if err := Fprint(&output, list); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "GET     /workspace/{workspace}/opslag/{id}  posts.show") {
		t.Fatalf("Fprint:\n%s", output.String())
	}
}

// pointerPost has its route methods on the pointer, like most models.
type pointerPost struct{ Workspace, ID int }

func (model *pointerPost) RouteParams() map[string]any {
	return map[string]any{"workspace": model.Workspace, "id": model.ID}
}

type pointerKeyed struct{ ID int }

func (model *pointerKeyed) RouteKey() any { return model.ID }

// A model given by value works like one given by pointer, also when its
// methods have a pointer receiver (e.g. {{range}} over a []Post).
func TestModelByValueWithPointerMethods(t *testing.T) {
	setup(t)
	cases := []struct {
		params []any
		want   string
	}{
		{[]any{pointerPost{1, 4}}, "/workspace/1/opslag/4"},
		{[]any{&pointerPost{1, 4}}, "/workspace/1/opslag/4"},
		{[]any{1, pointerKeyed{4}}, "/workspace/1/opslag/4"},
		{[]any{map[string]any{"workspace": 1, "id": pointerKeyed{4}}}, "/workspace/1/opslag/4"},
	}
	for _, testCase := range cases {
		got, err := URL("posts.show", testCase.params...)
		if err != nil || got != testCase.want {
			t.Errorf("URL(posts.show, %v) = %q, %v; want %q", testCase.params, got, err, testCase.want)
		}
	}
	if _, err := URL("posts.show", 1, struct{ ID int }{4}); err != nil {
		t.Errorf("a plain struct is still one positional value: %v", err)
	}
}

// A browser takes "." and ".." in an address as "here" and "up", also when they
// are written %2e%2e, so the link went to another page than the route's. Two
// slashes in front are the address of another site.
func TestValuesThatLeadToAnotherAddress(t *testing.T) {
	setup(t)
	if err := Register("page", "GET", "/{path...}"); err != nil {
		t.Fatal(err)
	}
	for _, testCase := range []struct {
		name   string
		params []any
	}{
		{"posts.show", []any{1, ".."}},
		{"posts.show", []any{1, "."}},
		{"posts.show", []any{map[string]any{"workspace": "..", "id": 4}}},
		{"files.show", []any{".."}},
		{"files.show", []any{"../admin"}},
		{"files.show", []any{"reports/../../admin"}},
		{"files.show", []any{"reports/."}},
		{"page", []any{"/evil.example/login"}},
	} {
		if got, err := URL(testCase.name, testCase.params...); err == nil {
			t.Errorf("URL(%q, %v) = %q; want an error", testCase.name, testCase.params, got)
		}
	}
	for _, testCase := range []struct {
		name, value, want string
	}{
		{"files.show", "reports/2026/may.pdf", "/files/reports/2026/may.pdf"},
		{"files.show", ".well-known/..hidden/a..b", "/files/.well-known/..hidden/a..b"},
		{"files.show", "...", "/files/..."},
		{"files.show", "reports/", "/files/reports/"},
		{"files.show", "%2e%2e", "/files/%252e%252e"},
		{"files.show", `..\admin`, `/files/..%5Cadmin`},
		{"page", "evil.example", "/evil.example"},
	} {
		if got, err := URL(testCase.name, testCase.value); err != nil || got != testCase.want {
			t.Errorf("URL(%q, %q) = %q, %v; want %q", testCase.name, testCase.value, got, err, testCase.want)
		}
	}
	if got, err := URL("posts.show", 1, "a/../b"); err != nil || got != "/workspace/1/opslag/a%2F..%2Fb" {
		t.Errorf("a slash in a value that is one part of the path is escaped: %q, %v", got, err)
	}
}
