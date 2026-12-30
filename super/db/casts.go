package db

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"
)

// Casts.
//
// A property of type string, int64, float64, bool or time.Time is mapped with
// just a pointer to it. A cast maps the other ones, by converting between the
// property and the column:
//
//	return Columns{
//		"name":       &customer.Name,
//		"address":    JSON(&customer.Address),
//		"deleted_at": Nullable(&customer.DeletedAt),
//		"status":     Enum(&customer.Status, StatusLead, StatusActive),
//	}
//
// The property keeps its own Go type; only Columns knows about the cast. A
// value that can't be written makes Save and Update return an error before the
// database is touched. One that can't be read is reported by Err.

// Cast converts one property to and from its column. Implement it to make a
// cast of your own; it holds a pointer to the property.
type Cast interface {
	// ToDatabase is the value to write: nil for NULL, else a string, int64,
	// float64, bool, []byte or time.Time. The same property must always give
	// the same value: that is how Update sees whether it was changed.
	ToDatabase() (any, error)

	// FromDatabase sets the property from a value read, which is nil for NULL.
	// It must leave the property alone when it returns an error.
	FromDatabase(value any) error
}

// ─── JSON ────────────────────────────────────────────────────────────────────

type jsonCast[T any] struct{ field *T }

// JSON stores a struct, slice or map as JSON, in a TEXT, JSON or JSONB column.
// A nil slice, map or pointer is stored as NULL.
func JSON[T any](field *T) Cast {
	return jsonCast[T]{field}
}

func (cast jsonCast[T]) ToDatabase() (any, error) {
	encoded, err := json.Marshal(*cast.field)
	if err != nil {
		return nil, err
	}
	if string(encoded) == "null" {
		return nil, nil
	}
	return string(encoded), nil
}

func (cast jsonCast[T]) FromDatabase(value any) error {
	var decoded T // a new one, so nothing of the old value is merged in
	switch encoded := value.(type) {
	case nil:
	case string:
		if err := json.Unmarshal([]byte(encoded), &decoded); err != nil {
			return err
		}
	case []byte:
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			return err
		}
	default:
		// SQLite turns a JSON number into a number in a column declared JSON.
		number, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(number, &decoded); err != nil {
			return err
		}
	}
	*cast.field = decoded
	return nil
}

// ─── Nullable ────────────────────────────────────────────────────────────────

type nullableCast[T any] struct{ field **T }

// Nullable maps a pointer property to a column that can be NULL: nil is NULL.
//
//	DeletedAt *time.Time
//
//	"deleted_at": Nullable(&customer.DeletedAt),
func Nullable[T ~string | ~int | ~int64 | ~float64 | ~bool | time.Time](field **T) Cast {
	return nullableCast[T]{field}
}

func (cast nullableCast[T]) holdsTime() bool {
	_, ok := any(cast.field).(**time.Time)
	return ok
}

func (cast nullableCast[T]) ToDatabase() (any, error) {
	if *cast.field == nil {
		return nil, nil
	}
	return plainValue(**cast.field), nil
}

func (cast nullableCast[T]) FromDatabase(value any) error {
	if value == nil {
		*cast.field = nil
		return nil
	}
	converted := new(T)
	if err := assign(converted, value); err != nil {
		return err
	}
	*cast.field = converted
	return nil
}

// ─── Enum ────────────────────────────────────────────────────────────────────

type enumCast[T ~string | ~int | ~int64] struct {
	field   *T
	allowed []T
}

// Enum only lets the allowed values be written, as text or as a whole number.
// The property's zero value ("" or 0) is only allowed when it is listed.
//
// Any value can be read, so rows with a value that is no longer allowed can
// still be loaded; it has to be changed before the row can be updated. NULL is
// read as the zero value, and stays NULL until the property is changed.
func Enum[T ~string | ~int | ~int64](field *T, allowed ...T) Cast {
	return enumCast[T]{field, allowed}
}

func (cast enumCast[T]) ToDatabase() (any, error) {
	value := plainValue(*cast.field)
	names := make([]string, len(cast.allowed))
	for index, allowed := range cast.allowed {
		if allowed == *cast.field {
			return value, nil
		}
		names[index] = fmt.Sprintf("%#v", plainValue(allowed))
	}
	return nil, fmt.Errorf("%#v is not allowed, use one of %s", value, strings.Join(names, ", "))
}

func (cast enumCast[T]) FromDatabase(value any) error {
	var converted T
	if value != nil {
		if err := assign(&converted, value); err != nil {
			return err
		}
	}
	*cast.field = converted
	return nil
}

// plainValue is value without its named type: a Status is written as a string.
func plainValue(value any) any {
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.String:
		return reflected.String()
	case reflect.Int, reflect.Int64:
		return reflected.Int()
	case reflect.Float64:
		return reflected.Float()
	case reflect.Bool:
		return reflected.Bool()
	}
	return value // time.Time
}
