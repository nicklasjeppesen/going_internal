package relationship

import (
	"fmt"
	"log/slog"
	"reflect"
	"runtime"
	"strings"

	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

// Loader is implemented by every relationship loader (BelongsTo, HasMany, etc.),
// which can be resolved by name and eager-loaded.
type Loader interface {
	Load()
	LoadMany(parents []ISystemFields, relationkey string)
}

// LoadSingle resolves the relation method with the given name on a single
// parent and eager-loads it via Load(). It returns why that failed: there is no
// such relation, or the database error.
func LoadSingle(child any, relationkey string) error {
	loader, err := relationLoader(child, relationkey)
	if err != nil {
		return err
	}
	loader.Load()
	return LoadError(loader)
}

// LoadMany is LoadSingle for many parents, with one query. The relation method
// is called on owner.
func LoadMany(owner any, parents []ISystemFields, relationkey string) error {
	loader, err := relationLoader(owner, relationkey)
	if err != nil {
		return err
	}
	loader.LoadMany(parents, relationkey)
	return LoadError(loader)
}

// LoadError is why the last Load or LoadMany of a relation failed, or nil.
func LoadError(loader Loader) error {
	if relation, ok := loader.(interface{ Err() error }); ok {
		return relation.Err()
	}
	return nil
}

// relationLoader calls the relation method relationkey on child. A name that
// isn't a relation is an error: the relation would otherwise just look empty.
func relationLoader(child any, relationkey string) (Loader, error) {
	method := reflect.ValueOf(child).MethodByName(relationkey)
	if method.IsValid() && method.Type().NumIn() == 0 && method.Type().NumOut() > 0 {
		if loader, ok := method.Call(nil)[0].Interface().(Loader); ok {
			return loader, nil
		}
	}
	err := fmt.Errorf("db: With(%q): %T has no relation method %s()", relationkey, child, relationkey)
	slog.Error("relation not loaded", "error", err)
	return nil, err
}

// parentKey returns the parent's value for localKey (normally "id"), which a
// child gets as its foreign key. Holder is the empty child prototype the
// relation was built with, so the id must never be taken from there.
func parentKey(parent ISystemFields, localKey string) (any, error) {
	if localKey == "" {
		localKey = parent.PrimaryKeyName()
	}
	value, err := parent.Value(localKey)
	if err != nil {
		return nil, fmt.Errorf("relationship: parent has no column %q: %w", localKey, err)
	}
	if value == nil {
		return nil, fmt.Errorf("relationship: parent's %q is empty", localKey)
	}
	return value, nil
}

func removeTrailingS(input string) string {
	// queries -> query
	if strings.HasSuffix(strings.ToLower(input), "ies") {
		var newInput = input[:len(input)-3]
		return newInput + "y"
	}

	if strings.HasSuffix(strings.ToLower(input), "s") {
		return input[:len(input)-1]
	}
	return input
}

func PivotTableName(a, b string) string {
	a = strings.ToLower(a)
	b = strings.ToLower(b)

	if a > b {
		a, b = b, a
	}
	return a + "_" + b
}

// Get the name of the caller method, used to get the relationship name
func CallerMethodName() string {
	pc, _, _, ok := runtime.Caller(3)
	if !ok {
		return ""
	}
	fn := runtime.FuncForPC(pc)
	if fn == nil {
		return ""
	}

	// e.g.: "main.(*User).Company"
	full := fn.Name()
	parts := strings.Split(full, ".")
	return parts[len(parts)-1]
}
