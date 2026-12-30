package util

import (
	"encoding/json"
	"testing"
	"time"
)

type plain struct {
	Name string
	When time.Time
	Next *plain
}
type byPointer struct{ Name string }

func (*byPointer) MarshalJSON() ([]byte, error) { return []byte(`"by pointer"`), nil }

type holder struct{ Inside byPointer }
type withToJson struct{ Name string }

func (value withToJson) ToJson() any { return map[string]any{"name": value.Name} }

// A slice must give the JSON it gave when it was made into an []any.
func TestSlicesGiveTheSameJSON(t *testing.T) {
	moment := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	for want, value := range map[string]any{
		`[{"Name":"a","When":"2026-01-02T03:04:05.000000006Z","Next":null}]`: []plain{{"a", moment, nil}},
		`[]`:                        []plain(nil),
		`[1,2]`:                     []byte{1, 2},
		`[{"Name":"x"}]`:            []byPointer{{"x"}},
		`["by pointer"]`:            []*byPointer{{"x"}},
		`[{"Inside":{"Name":"x"}}]`: []holder{{byPointer{"x"}}},
		`[{"name":"b"}]`:            []withToJson{{"b"}},
		`[{"Name":"c"},3]`:          []any{withToJson{"c"}, 3},
	} {
		got, err := json.Marshal(HasJsonFunc(value))
		if err != nil || string(got) != want {
			t.Errorf("%T = %s, %v, want %s", value, got, err, want)
		}
	}
}
