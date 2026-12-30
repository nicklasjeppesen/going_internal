package drivers

import (
	"testing"
	"time"
)

// quickTime must read a text as the driver does, or leave it to the driver.
func TestQuickTime(t *testing.T) {
	parent := &SQLite{}
	quick := 0
	for _, text := range []string{
		"2026-01-02 03:04:05", "2026-01-02 03:04:05+00:00", "2026-01-02 03:04:05.1+00:00", "2026-12-31 23:59:59.123456789+00:00",
		"2024-02-29 00:00:00", "0001-01-01 00:00:00+00:00", "2026-01-02 03:04:05.000000001",
		"2026-02-29 00:00:00", "2026-13-01 00:00:00", "2026-00-01 00:00:00", "2026-01-00 00:00:00", "2026-01-32 00:00:00",
		"2026-01-02 24:00:00", "2026-01-02 03:60:05", "2026-01-02 03:04:60", "2026-01-02 03:04:05.", "2026-01-02 03:04:05.1234567891",
		"2026-01-02 03:04:05+02:00", "2026-01-02T03:04:05Z", "2026-01-02", "", "yesterday", "2026-01-02 03:04:0x", "-026-01-02 03:04:05",
		"2026-01-02 03:04:05.12x+00:00", "2026-01-02 03:04:05,5", "2026-01-02 +3:04:05",
	} {
		moment, ok := quickTime(text)
		if !ok {
			continue
		}
		quick++
		if want, err := parent.ParseTime_(text); err != nil || moment != want || moment.Location() != time.UTC {
			t.Errorf("quickTime(%q) = %v, want %v, %v", text, moment, want, err)
		}
	}
	if quick != 7 {
		t.Errorf("%d texts were read quickly, want 7", quick)
	}
}
