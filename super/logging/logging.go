// Package logging sets up the app's log. Going itself, and the app, log with
// the standard library's log/slog:
//
//	slog.Info("order paid", "order", order.Id, "amount", order.Amount)
//
// The environment decides what the log looks like:
//
//   - LOG_FORMAT: json (one JSON object per line, for a log service) or text
//     (key=value). Without it, lines look like those of the log package.
//   - LOG_LEVEL: debug, info (the default), warn or error. Lines below it are
//     left out. debug also shows every query the models run.
//   - DB_SLOW_QUERY_MS: a query that takes this many milliseconds or longer is
//     logged as a warning. 500 when it is empty, and 0 turns it off.
//
// An app that wants something else calls slog.SetDefault with its own handler
// after app.NewApp and leaves LOG_FORMAT empty.
package logging

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/nicklasjeppesen/going_internal/super/constants"
)

// plain is the handler slog has until something else is chosen.
var plain = slog.Default().Handler()

// Setup makes the log follow LOG_FORMAT and LOG_LEVEL. app.NewApp calls it. A
// value it doesn't know is an error, and the log stays as it was.
func Setup() error {
	format := strings.ToLower(strings.TrimSpace(os.Getenv(constants.LOG_FORMAT)))
	level := slog.LevelInfo
	if text := strings.TrimSpace(os.Getenv(constants.LOG_LEVEL)); text != "" {
		if err := level.UnmarshalText([]byte(text)); err != nil {
			return fmt.Errorf("%s is %q, use debug, info, warn or error", constants.LOG_LEVEL, text)
		}
	}

	options := &slog.HandlerOptions{Level: level}
	switch format {
	case "":
		slog.SetLogLoggerLevel(level)
		return nil
	case "json":
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, options)))
	case "text":
		slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, options)))
	default:
		return fmt.Errorf("%s is %q, use json or text", constants.LOG_FORMAT, format)
	}
	// Lines from the log package have no level of their own. They must not
	// disappear with LOG_LEVEL=error: log.Fatal writes there why the app stops.
	slog.SetLogLoggerLevel(max(level, slog.LevelInfo))
	return nil
}

// Panic logs a recovered panic and where it happened.
func Panic(message string, recovered any, stack []byte, attributes ...any) {
	if slog.Default().Handler() == plain {
		// A stack trace is only readable on more than one line.
		log.Printf("PANIC RECOVERED: %s%s: %v\nStack Trace:\n%s", message, inline(attributes), recovered, stack)
		return
	}
	slog.Error(message, append(attributes, "error", fmt.Sprint(recovered), "stack", string(stack))...)
}

// inline is attributes as " key=value".
func inline(attributes []any) string {
	var text strings.Builder
	for index := 0; index+1 < len(attributes); index += 2 {
		fmt.Fprintf(&text, " %v=%q", attributes[index], fmt.Sprint(attributes[index+1]))
	}
	return text.String()
}

const defaultSlowQuery = 500 * time.Millisecond

// slowQuery is how long a query may take before it is logged, or 0 for never.
func slowQuery() time.Duration {
	milliseconds, err := strconv.Atoi(strings.TrimSpace(os.Getenv(constants.DB_SLOW_QUERY_MS)))
	if err != nil || milliseconds < 0 {
		return defaultSlowQuery
	}
	return time.Duration(milliseconds) * time.Millisecond
}

// Query logs a query that began at started when it was slow, and every query
// with LOG_LEVEL=debug. The values are left out, since they can be secret: sql
// has their placeholders. Call it with defer when the query begins.
func Query(ctx context.Context, started time.Time, sql string) {
	duration := time.Since(started)
	level, message := slog.LevelDebug, "query"
	if limit := slowQuery(); limit > 0 && duration >= limit {
		level, message = slog.LevelWarn, "slow query"
	}
	slog.Log(ctx, level, message, "duration_ms", float64(duration.Microseconds())/1000, "sql", sql)
}
