package route

import (
	"strings"
	"testing"
)

func TestLink(t *testing.T) {
	setup(t)
	cases := []struct {
		link Link
		want string
	}{
		{To("posts.show", 1, 4), "/workspace/1/opslag/4"},
		{To("posts.show", post{1, 4}).Fragment("kommentar-7"), "/workspace/1/opslag/4#kommentar-7"},
		{To("posts.index", 1).Query("vis", "flyt", "side", 2), "/workspace/1/opslag?side=2&vis=flyt"},
		{To("posts.index", 1).Query(Query{"vis": "flyt"}).Query("side", 2).Fragment("top"), "/workspace/1/opslag?side=2&vis=flyt#top"},
		{To("posts.index", 1, Query{"a": 1}).Query("b", 2), "/workspace/1/opslag?a=1&b=2"},
		{To("posts.index", 1).Fragment("a b"), "/workspace/1/opslag#a%20b"},
		{To("posts.index", 1).Fragment("x").Fragment(""), "/workspace/1/opslag"},
	}
	for _, testCase := range cases {
		if got, err := testCase.link.URL(); err != nil || got != testCase.want {
			t.Errorf("%+v = %q, %v; want %q", testCase.link, got, err, testCase.want)
		}
		if got := testCase.link.String(); got != testCase.want {
			t.Errorf("String() = %q; want %q", got, testCase.want)
		}
	}
}

// Query and Fragment return a new Link; the one they are called on stays.
func TestLinkIsAValue(t *testing.T) {
	setup(t)
	base := To("posts.index", 1).Query("side", 1)
	first := base.Query("vis", "a")
	second := base.Query("vis", "b").Fragment("x")
	if got := base.String(); got != "/workspace/1/opslag?side=1" {
		t.Errorf("base changed: %q", got)
	}
	if got := first.String(); got != "/workspace/1/opslag?side=1&vis=a" {
		t.Errorf("first = %q", got)
	}
	if got := second.String(); got != "/workspace/1/opslag?side=1&vis=b#x" {
		t.Errorf("second = %q", got)
	}
}

func TestLinkErrors(t *testing.T) {
	setup(t)
	cases := []struct {
		link Link
		want string
	}{
		{To("nope"), `no route is named "nope"`},
		{To("posts.show", 1), "got 1 value"},
		{To("posts.index", 1).Query("vis"), "key/value pairs"},
		{To("posts.index", 1).Query(7, "x"), "key 7 is not a string"},
		{To("posts.index", 1).Query("a", 1).Query("a", 2), `"a" is given twice`},
		{To("posts.index", 1).Query("vis").Query("side", 2).Fragment("x"), "key/value pairs"}, // the first mistake is kept
	}
	for _, testCase := range cases {
		if _, err := testCase.link.URL(); err == nil || !strings.Contains(err.Error(), testCase.want) {
			t.Errorf("%+v: error %v, want one containing %q", testCase.link, err, testCase.want)
		}
	}
	defer func() {
		if recovered := recover(); recovered == nil || !strings.Contains(recovered.(string), "nope") {
			t.Fatalf("String must panic on a mistake, got %v", recovered)
		}
	}()
	_ = To("nope").String()
}

// Without a model, a link takes values in path order or by name with Param,
// and Query and Fragment chain on both.
func TestLinkWithPlainValues(t *testing.T) {
	setup(t)
	cases := []struct {
		link Link
		want string
	}{
		{To("posts.show", 4, 17).Fragment("tjekliste"), "/workspace/4/opslag/17#tjekliste"},
		{To("posts.show").Param("workspace", 4).Param("id", 17).Query("vis", "flyt").Fragment("filer"), "/workspace/4/opslag/17?vis=flyt#filer"},
		{To("posts.show").Param("id", 17).Param("workspace", 4), "/workspace/4/opslag/17"},
		{To("posts.show", workspace{4}).Param("id", 17), "/workspace/4/opslag/17"},
		{To("posts.show", 17).Param("workspace", 4), "/workspace/4/opslag/17"},
		{To("posts.show", post{4, 17}).Param("id", 17), "/workspace/4/opslag/17"}, // the same value twice is fine
	}
	for _, testCase := range cases {
		if got, err := testCase.link.URL(); err != nil || got != testCase.want {
			t.Errorf("%+v = %q, %v; want %q", testCase.link, got, err, testCase.want)
		}
	}

	base := To("posts.show").Param("workspace", 4)
	first, second := base.Param("id", 1), base.Param("id", 2)
	if first.String() != "/workspace/4/opslag/1" || second.String() != "/workspace/4/opslag/2" {
		t.Errorf("Param changed a shared link: %q %q", first.String(), second.String())
	}

	for _, testCase := range []struct {
		link Link
		want string
	}{
		{To("posts.show").Param("workspace", 4), "missing [id]"},
		{To("posts.show").Param("workspace", 4).Param("id", 17).Param("side", 2), "[side] not in the path"},
		{To("posts.show").Param("workspace", 4).Param("workspace", 5), "{workspace} twice"},
		{To("posts.show").Param("workspace", 4).Param("id", nil), "nil"},
		{To("posts.show", post{4, 17}).Param("id", 18), "{id} is given twice"},
	} {
		if _, err := testCase.link.URL(); err == nil || !strings.Contains(err.Error(), testCase.want) {
			t.Errorf("%+v: error %v, want one containing %q", testCase.link, err, testCase.want)
		}
	}
}
