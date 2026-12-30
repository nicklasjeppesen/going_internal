package relationship

import (
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nicklasjeppesen/going_internal/super/db/internal/model"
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

// callerMethod is the relation method that made a relation. What the relation
// loads is kept under the method's name, and Items and Item find it there again.
//
//	func (project *Project) Tasks() *HasManyRelation[*Task]  { return project.HasMany(…) }
//	func (project *Project) Urgent() *HasManyRelation[*Task] { return project.Tasks().Where("urgent", 1) }
//
// Urgent is built on Tasks, but is a relation of its own. So these are the
// functions of all the relation methods that were running, the innermost first:
// Tasks and Urgent.
type callerMethod []string

// callerMethodOf finds the relation method that is making a relation for parent.
// Call it from New….
func callerMethodOf(parent any) callerMethod {
	call := relationCall{modelType: model.Type(parent)}
	runtime.Callers(3, call.stack[:]) // after Callers, callerMethodOf and New…
	if caller, ok := (*knownCallers.Load())[call]; ok {
		return caller
	}
	caller, isWhole := callerMethodIn(call.modelType, runtime.CallersFrames(call.stack[:]))
	if !isWhole {
		caller, _ = callerMethodIn(call.modelType, callersFrom(4)) // after Callers, callersFrom, callerMethodOf and New…
		return caller
	}
	remember(call, caller)
	return caller
}

// relationCall is a place in the code where a relation is made: the innermost
// functions that were running. It always gives the same callerMethod.
type relationCall struct {
	modelType reflect.Type
	stack     [8]uintptr
}

// knownCallers is the callerMethod of the places that have made a relation.
// Finding out takes long, and a page can ask for the relations of many rows. The
// map is never changed, only replaced, so it is read without a lock.
var (
	knownCallers = newKnownCallers()
	remembering  sync.Mutex
)

// maxKnownCallers is how many are remembered; then it starts over.
const maxKnownCallers = 2000

func newKnownCallers() *atomic.Pointer[map[relationCall]callerMethod] {
	var known atomic.Pointer[map[relationCall]callerMethod]
	known.Store(&map[relationCall]callerMethod{})
	return &known
}

func remember(call relationCall, caller callerMethod) {
	remembering.Lock()
	defer remembering.Unlock()
	known := map[relationCall]callerMethod{}
	if old := *knownCallers.Load(); len(old) < maxKnownCallers {
		maps.Copy(known, old)
	}
	known[call] = caller
	knownCallers.Store(&known)
}

// callerMethodIn is callerMethodOf for the functions in frames. isWhole is false
// when there are too few of them to tell.
func callerMethodIn(modelType reflect.Type, frames *runtime.Frames) (caller callerMethod, isWhole bool) {
	frame, more := frames.Next()
	for more && strings.Contains(frame.Function, "/super/db.(*ActiveRecord[") {
		frame, more = frames.Next()
	}
	caller = callerMethod{frame.Function}
	for more && modelType != nil {
		frame, more = frames.Next()
		if !isRelationMethod(modelType, frame.Function) {
			return caller, true
		}
		caller = append(caller, frame.Function)
	}
	return caller, more
}

// name is the outermost method that has returned the relation. One that is still
// running hasn't: it is only reading the relation, to make its own.
//
//	func (project *Project) Rest() *HasManyRelation[*Task] {
//		tasks := project.Tasks().Items() // these are Tasks, not Rest
//		return project.HasMany(…).Where("id", ">", tasks[0].Id)
//	}
func (caller callerMethod) name() string {
	outermost := len(caller) - 1
	if outermost > 0 {
		running := map[string]int{}
		for frames, more := callersFrom(4), true; more; {
			var frame runtime.Frame
			frame, more = frames.Next()
			running[frame.Function]++
		}
		for outermost > 0 && running[caller[outermost]] > 0 {
			running[caller[outermost]]--
			outermost--
		}
	}
	return methodName(caller[outermost])
}

// callersFrom is the call stack without its skip innermost functions.
func callersFrom(skip int) *runtime.Frames {
	callers := make([]uintptr, 32)
	return runtime.CallersFrames(callers[:runtime.Callers(skip, callers)])
}

// methodName is "Company" for "main.(*User).Company".
func methodName(function string) string {
	return function[strings.LastIndex(function, ".")+1:]
}

// isRelationMethod is true when function is a method of modelType that takes nothing
// and returns a relation. A method of the same name on something else, such as a
// request handler, isn't one.
func isRelationMethod(modelType reflect.Type, function string) bool {
	method, ok := modelType.MethodByName(methodName(function))
	if !ok || method.Type.NumIn() != 1 || method.Type.NumOut() != 1 || !method.Type.Out(0).Implements(reflect.TypeFor[Loader]()) {
		return false
	}
	symbol := runtime.FuncForPC(method.Func.Pointer())
	withoutPointer := strings.NewReplacer("(*", "", ")", "")
	return symbol != nil && withoutPointer.Replace(symbol.Name()) == withoutPointer.Replace(function)
}
