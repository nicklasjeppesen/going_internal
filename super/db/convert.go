package db

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/mattn/go-sqlite3"
)

// toBool converts a database value to a bool. SQLite has no boolean type: a
// column declared BOOLEAN is read as a bool, one declared INTEGER as 0 or 1.
func toBool(value any) (bool, error) {
	switch v := value.(type) {
	case bool:
		return v, nil
	case int64:
		return v != 0, nil
	}
	return false, fmt.Errorf("can't read a %T column into a bool", value)
}

// toTime converts a database value to a time. SQLite has no time type: a column
// declared TIMESTAMP, DATETIME or DATE is read as a time, one declared TEXT as
// the text the time was stored as.
func toTime(value any) (time.Time, error) {
	switch v := value.(type) {
	case time.Time:
		return v, nil
	case string:
		text := strings.TrimSuffix(v, "Z")
		for _, format := range sqlite3.SQLiteTimestampFormats {
			if parsed, err := time.ParseInLocation(format, text, time.UTC); err == nil {
				return parsed, nil
			}
		}
		return time.Time{}, fmt.Errorf("can't read %q into a time.Time", v)
	}
	return time.Time{}, fmt.Errorf("can't read a %T column into a time.Time", value)
}

// assign sets *target, which may be of a named type such as Status, from a
// database value. Postgres hands the types it has no Go type for, such as its
// own enums and NUMERIC, over as bytes.
func assign[T any](target *T, value any) error {
	if bytes, ok := value.([]byte); ok {
		value = string(bytes)
	}
	reflected := reflect.ValueOf(target).Elem()

	if moment, ok := any(target).(*time.Time); ok {
		converted, err := toTime(value)
		if err != nil {
			return err
		}
		*moment = converted
		return nil
	}

	switch reflected.Kind() {
	case reflect.String:
		if text, ok := value.(string); ok {
			reflected.SetString(text)
			return nil
		}
	case reflect.Int, reflect.Int64:
		if number, ok := value.(int64); ok && !reflected.OverflowInt(number) {
			reflected.SetInt(number)
			return nil
		}
	case reflect.Float64:
		switch number := value.(type) {
		case float64:
			reflected.SetFloat(number)
			return nil
		case int64:
			reflected.SetFloat(float64(number))
			return nil
		case string:
			parsed, err := strconv.ParseFloat(number, 64)
			if err != nil {
				return err
			}
			reflected.SetFloat(parsed)
			return nil
		}
	case reflect.Bool:
		converted, err := toBool(value)
		if err != nil {
			return err
		}
		reflected.SetBool(converted)
		return nil
	}
	return fmt.Errorf("can't read a %T column into a %T", value, *target)
}
