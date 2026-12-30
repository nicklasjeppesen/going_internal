package relationship

import (
	"slices"
	"testing"
)

func TestKnownCallersDontGrowForever(t *testing.T) {
	before := knownCallers.Load()
	t.Cleanup(func() { knownCallers.Store(before) })
	for number := range 2*maxKnownCallers + 10 {
		call := relationCall{stack: [8]uintptr{uintptr(number)}}
		remember(call, callerMethod{"method"})
		if known := *knownCallers.Load(); len(known) > maxKnownCallers || !slices.Equal(known[call], callerMethod{"method"}) {
			t.Fatalf("after %d: %d are known, and this one is %v", number+1, len(known), known[call])
		}
	}
}

func TestCountKeyIsTheSameForEveryTypeOfNumber(t *testing.T) {
	for _, value := range []any{int64(12), 12, int32(12), uint8(12), "12"} {
		if got := countKey(value); got != "12" {
			t.Errorf("countKey(%T) = %q", value, got)
		}
	}
}
