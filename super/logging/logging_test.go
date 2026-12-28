package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

// captured runs write with the given environment and returns what was logged.
func captured(t *testing.T, format, level string, write func()) string {
	t.Helper()
	t.Setenv("LOG_FORMAT", format)
	t.Setenv("LOG_LEVEL", level)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	standardError, before, flags := os.Stderr, slog.Default(), log.Flags()
	os.Stderr = writer
	log.SetOutput(writer)
	defer func() {
		os.Stderr = standardError
		slog.SetDefault(before)
		slog.SetLogLoggerLevel(slog.LevelInfo)
		log.SetFlags(flags)
		log.SetOutput(standardError)
	}()
	if err := Setup(); err != nil {
		t.Fatal(err)
	}
	write()
	writer.Close()
	logged, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return string(logged)
}

func TestJSON(t *testing.T) {
	logged := captured(t, "json", "", func() {
		slog.Debug("hidden")
		slog.Info("order paid", "order", 7)
		log.Print("from the log package")
		Panic("job panicked", "boom", []byte("line 1\nline 2"), "job", "Clean")
	})
	var lines []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logged), "\n") {
		var fields map[string]any
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		lines = append(lines, fields)
	}
	if len(lines) != 3 || lines[0]["msg"] != "order paid" || lines[0]["order"] != 7.0 || lines[1]["msg"] != "from the log package" {
		t.Fatalf("lines = %v", lines)
	}
	if panicked := lines[2]; panicked["level"] != "ERROR" || panicked["job"] != "Clean" || panicked["error"] != "boom" || panicked["stack"] != "line 1\nline 2" {
		t.Errorf("panic = %v", panicked)
	}
}

func TestLevelNeverHidesTheLogPackage(t *testing.T) {
	for _, format := range []string{"json", "text"} {
		logged := captured(t, format, "error", func() {
			slog.Warn("hidden")
			log.Print("why the app stops")
		})
		if strings.Contains(logged, "hidden") || !strings.Contains(logged, "why the app stops") {
			t.Errorf("%s: %s", format, logged)
		}
	}
}

func TestWithoutFormatItLooksLikeTheLogPackage(t *testing.T) {
	logged := captured(t, "", "warn", func() {
		slog.Info("hidden")
		slog.Warn("shown", "order", 7)
		Panic("job panicked", "boom", []byte("line 1\nline 2"), "job", "Clean")
	})
	if strings.Contains(logged, "hidden") || !strings.Contains(logged, "WARN shown order=7\n") || !strings.Contains(logged, "job=\"Clean\": boom\nStack Trace:\nline 1\nline 2") {
		t.Errorf("logged = %s", logged)
	}
}

func TestUnknownSettingsAreErrors(t *testing.T) {
	for _, setting := range [][2]string{{"xml", ""}, {"", "loud"}, {"json", "loud"}, {"# json or text", ""}} {
		t.Setenv("LOG_FORMAT", setting[0])
		t.Setenv("LOG_LEVEL", setting[1])
		before := slog.Default()
		if err := Setup(); err == nil || slog.Default() != before {
			t.Errorf("%q: error = %v", setting, err)
		}
	}
}

func TestSlowQueries(t *testing.T) {
	for name, test := range map[string]struct {
		limit, level string
		took         time.Duration
		want         string
	}{
		"slow":                 {"", "", 600 * time.Millisecond, "slow query"},
		"fast":                 {"", "", 400 * time.Millisecond, ""},
		"own limit":            {"100", "", 200 * time.Millisecond, "slow query"},
		"turned off":           {"0", "", time.Hour, ""},
		"not a number":         {"# ms", "", time.Second, "slow query"},
		"every query":          {"", "debug", 0, `msg=query`},
		"debug and turned off": {"0", "debug", time.Hour, `msg=query`},
	} {
		t.Setenv("DB_SLOW_QUERY_MS", test.limit)
		logged := captured(t, "text", test.level, func() {
			Query(context.Background(), time.Now().Add(-test.took), "SELECT 1")
		})
		if (test.want == "") != (logged == "") || !strings.Contains(logged, test.want) {
			t.Errorf("%s: logged = %q", name, logged)
		}
	}
}

func TestQueryOnlyLogsTheSQL(t *testing.T) {
	var logged bytes.Buffer
	before := slog.Default()
	defer slog.SetDefault(before)
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, nil)))
	Query(context.Background(), time.Now().Add(-1500*time.Millisecond), "SELECT id FROM users WHERE email = ?1")
	var fields map[string]any
	if err := json.Unmarshal(logged.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	if duration, _ := fields["duration_ms"].(float64); duration < 1500 || duration > 3000 || fields["sql"] != "SELECT id FROM users WHERE email = ?1" || fields["level"] != "WARN" {
		t.Errorf("fields = %v", fields)
	}
}
