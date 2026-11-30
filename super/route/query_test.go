package route

import (
	"reflect"
	"strings"
	"testing"
)

func TestQuery(t *testing.T) {
	setup(t)
	var nothing *int
	cases := []struct {
		name   string
		params []any
		want   string
	}{
		{"posts.index", []any{1, Query{"side": 2}}, "/workspace/1/opslag?side=2"},
		{"posts.index", []any{Query{"side": 2}, workspace{1}}, "/workspace/1/opslag?side=2"},
		{"posts.index", []any{1, Query{"q": "a b&c", "tag": []string{"x", "y"}}}, "/workspace/1/opslag?q=a+b%26c&tag=x&tag=y"},
		{"posts.index", []any{1, Query{"b": 2}, Query{"a": 1}}, "/workspace/1/opslag?a=1&b=2"},
		{"posts.index", []any{1, Query{"gone": nil, "also": nothing}}, "/workspace/1/opslag"},
		{"home", []any{Query{"side": 3}}, "/?side=3"},
	}
	for _, testCase := range cases {
		got, err := URL(testCase.name, testCase.params...)
		if err != nil || got != testCase.want {
			t.Errorf("URL(%q, %v) = %q, %v; want %q", testCase.name, testCase.params, got, err, testCase.want)
		}
	}

	if _, err := URL("posts.index", 1, Query{"a": 1}, Query{"a": 2}); err == nil || !strings.Contains(err.Error(), `"a" is given twice`) {
		t.Errorf("a query key twice: %v", err)
	}
	if _, err := URL("posts.index", Query{"side": 2}); err == nil || !strings.Contains(err.Error(), "got 0 value") {
		t.Errorf("a query does not fill a placeholder: %v", err)
	}
}

func TestCompile(t *testing.T) {
	cases := []struct {
		path   string
		fields []string
		parts  []patternPart
	}{
		{"/", nil, []patternPart{{text: "/"}}},
		{"/a/{id}", []string{"id"}, []patternPart{{text: "/a/"}, {field: "id"}}},
		{"/a/{x}/b/{rest...}", []string{"x", "rest"}, []patternPart{{text: "/a/"}, {field: "x"}, {text: "/b/"}, {field: "rest", wildcard: true}}},
		{"/a/{$}", nil, []patternPart{{text: "/a/"}}},
		{"/{a}{b}", []string{"a", "b"}, []patternPart{{text: "/"}, {field: "a"}, {field: "b"}}},
		{"/broken{", nil, []patternPart{{text: "/broken{"}}},
	}
	for _, testCase := range cases {
		compiled := compile(testCase.path)
		if !reflect.DeepEqual(compiled.fields, testCase.fields) || !reflect.DeepEqual(compiled.parts, testCase.parts) {
			t.Errorf("compile(%q) = %v %+v; want %v %+v", testCase.path, compiled.fields, compiled.parts, testCase.fields, testCase.parts)
		}
	}
}

func TestRegisterAgainAndOwners(t *testing.T) {
	setup(t)
	if err := Register("posts.show", "GET", "/workspace/{workspace}/opslag/{id}"); err != nil {
		t.Fatalf("the same route again: %v", err)
	}
	if err := RegisterFor("resource /x Show", "x.show", "GET", "/x/{id}"); err != nil {
		t.Fatal(err)
	}
	if err := RegisterFor("resource /x Show", "x.show", "GET", "/x/{post}"); err != nil {
		t.Fatalf("the same owner may move its name: %v", err)
	}
	if path, _ := Lookup("x.show"); path != "/x/{post}" {
		t.Fatalf("x.show = %q", path)
	}
	if err := Register("x.show", "GET", "/y/{id}"); err == nil {
		t.Fatal("another owner took the name")
	}
	Unregister("x.show")
	if _, found := Lookup("x.show"); found {
		t.Fatal("Unregister kept the name")
	}
}

// URL parses nothing per call; a link costs a map lookup and a join.
func BenchmarkURL(b *testing.B) {
	Reset()
	defer Reset()
	Register("posts.show", "GET", "/workspace/{workspace}/opslag/{id}")
	model := post{Workspace: 3, ID: 7}
	for b.Loop() {
		if _, err := URL("posts.show", model); err != nil {
			b.Fatal(err)
		}
	}
}
