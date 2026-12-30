package util

import (
	"encoding"
	"encoding/json"
	"reflect"
	"sync"
)

// sameAsJSON reports whether a slice of this type gives the same JSON as an
// []any with its elements. Then HasJsonFunc need not make one.
func sameAsJSON(slice reflect.Type) bool {
	if same, ok := sameJSON.Load(slice); ok {
		return same.(bool)
	}
	element := slice.Elem()
	_, hasToJson := element.MethodByName("ToJson")
	same := !hasToJson && element.Kind() != reflect.Interface && element.Kind() != reflect.Uint8 &&
		!writesItself(slice) && !writesItselfByPointer(element)
	sameJSON.Store(slice, same)
	return same
}

var sameJSON sync.Map // reflect.Type → bool

var (
	jsonMarshaler = reflect.TypeFor[json.Marshaler]()
	textMarshaler = reflect.TypeFor[encoding.TextMarshaler]()
)

func writesItself(value reflect.Type) bool {
	return value.Implements(jsonMarshaler) || value.Implements(textMarshaler)
}

// writesItselfByPointer reports whether the type, or a part of it, has a
// MarshalJSON or MarshalText on its pointer only. encoding/json calls it on the
// elements of a slice, but not on the values in an []any.
func writesItselfByPointer(value reflect.Type) bool {
	if writesItself(value) {
		return false
	}
	if writesItself(reflect.PointerTo(value)) {
		return true
	}
	switch value.Kind() {
	case reflect.Array:
		return writesItselfByPointer(value.Elem())
	case reflect.Struct:
		for index := range value.NumField() {
			if writesItselfByPointer(value.Field(index).Type) {
				return true
			}
		}
	}
	return false
}
