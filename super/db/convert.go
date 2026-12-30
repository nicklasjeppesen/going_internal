package db

import (
	"fmt"
	"reflect"
	"strconv"
	"time"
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

// assign sets *target, which may be of a named type such as Status, from a
// database value. Postgres hands the types it has no Go type for, such as its
// own enums and NUMERIC, over as bytes. A time stored as text has been made a
// time.Time by the driver before it gets here (see SystemFields.setProperty).
func assign[T any](target *T, value any) error {
	if bytes, ok := value.([]byte); ok {
		value = string(bytes)
	}
	reflected := reflect.ValueOf(target).Elem()

	if property, ok := any(target).(*time.Time); ok {
		if moment, ok := value.(time.Time); ok {
			*property = moment
			return nil
		}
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
