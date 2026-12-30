package request

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"strconv"
	"sync"

	"github.com/nicklasjeppesen/going_internal/super/internal/action"
)

// argument makes the value of one parameter of an action. values are those of
// the path that no parameter has taken yet; it takes the first one when it needs
// one.
type argument func(w http.ResponseWriter, r *http.Request, values *[]string) (reflect.Value, error)

// planCache has the arguments of each kind of action, by its type. An action's
// address can't be used for it: methods found by reflection all have the same.
var planCache sync.Map // reflect.Type → []argument

func getCallPlan(signature reflect.Type) []argument {
	if cached, found := planCache.Load(signature); found {
		return cached.([]argument)
	}
	plan := make([]argument, signature.NumIn())
	for index := range plan {
		plan[index] = argumentFor(signature.In(index))
	}
	planCache.Store(signature, plan)
	return plan
}

// argumentFor is the argument for a parameter of this type. It panics on a type
// the router has nothing for, which it finds when the app starts (see the action
// package).
func argumentFor(parameter reflect.Type) argument {
	switch action.KindOf(parameter) {
	case action.ResponseWriter:
		return func(w http.ResponseWriter, _ *http.Request, _ *[]string) (reflect.Value, error) {
			return reflect.ValueOf(w), nil
		}

	case action.HTTPRequest:
		return func(_ http.ResponseWriter, r *http.Request, _ *[]string) (reflect.Value, error) {
			return reflect.ValueOf(r), nil
		}

	case action.RequestBody:
		return bodyArgument(parameter)

	case action.Request:
		return func(w http.ResponseWriter, r *http.Request, _ *[]string) (reflect.Value, error) {
			given := reflect.New(parameter).Elem()
			given.Field(0).Set(reflect.ValueOf(w))
			given.Field(1).Set(reflect.ValueOf(r))
			return given, nil
		}

	case action.SignedInteger:
		// int, int8, int16, int32 and int64 (and named types of them, e.g. an ID
		// type), parsed for the type's size.
		return pathArgument(parameter, func(text string) (any, error) {
			return strconv.ParseInt(text, 10, parameter.Bits())
		})

	case action.UnsignedInteger:
		return pathArgument(parameter, func(text string) (any, error) {
			return strconv.ParseUint(text, 10, parameter.Bits())
		})

	case action.Text:
		return pathArgument(parameter, func(text string) (any, error) { return text, nil })
	}
	panic(fmt.Sprintf("request: an action can't take a %s", parameter))
}

// pathArgument is the argument that gets the next value of the path.
func pathArgument(parameter reflect.Type, parse func(text string) (any, error)) argument {
	return func(_ http.ResponseWriter, _ *http.Request, values *[]string) (reflect.Value, error) {
		if len(*values) == 0 {
			return reflect.Value{}, errors.New("missing parameter")
		}
		parsed, err := parse((*values)[0])
		*values = (*values)[1:]
		if err != nil {
			return reflect.Value{}, errors.New("invalid integer parameter")
		}
		return reflect.ValueOf(parsed).Convert(parameter), nil
	}
}

// bodyArgument is the argument for a RequestBodybase[T] or RequestBodybase[*T]:
// the request, and its body read into a new T.
func bodyArgument(parameter reflect.Type) argument {
	bodyField, _ := parameter.FieldByName("Body")
	bodyType := bodyField.Type
	isPointer := bodyType.Kind() == reflect.Pointer
	if isPointer {
		bodyType = bodyType.Elem()
	}
	return func(w http.ResponseWriter, r *http.Request, _ *[]string) (reflect.Value, error) {
		body := reflect.New(bodyType)
		if err := parseDataToOrm(r, body.Interface()); err != nil {
			return reflect.Value{}, err
		}
		if !isPointer {
			body = body.Elem()
		}
		given := reflect.New(parameter).Elem()
		given.Field(0).Set(reflect.ValueOf(Requestbase{w, r}))
		given.Field(1).Set(body)
		return given, nil
	}
}

// CallUnknownFunc calls an action with what its parameters ask for, and answers
// with what it returns. The action is a func, or the reflect.Value of one, such
// as a method the router has found on a controller. values are those of the path,
// in its order.
func CallUnknownFunc(called interface{}, values []string, w http.ResponseWriter, r *http.Request) {
	function, isValue := called.(reflect.Value)
	if !isValue {
		function = reflect.ValueOf(called)
	}

	plan := getCallPlan(function.Type())
	arguments := make([]reflect.Value, len(plan))
	for index, makeArgument := range plan {
		value, err := makeArgument(w, r, &values)
		if err != nil {
			answerBadInput(err, w, r)
			return
		}
		arguments[index] = value
	}
	handleReturnValues(function.Call(arguments), w, r)
}

// handleReturnValues answers with what an action returned:
//
//   - a func(http.ResponseWriter, *http.Request), also as a type of its own such
//     as http.HandlerFunc or response.RouteRedirect: it writes the answer
//   - an http.Handler: the same
//   - an error, alone or last: it is logged, and the answer is 500 without its
//     text
//   - nil, or nothing: the action has written the answer itself
//
// The router refuses an action that returns anything else when the app starts
// (see the action package).
func handleReturnValues(returnValues []reflect.Value, w http.ResponseWriter, r *http.Request) {
	if len(returnValues) == 0 {
		return
	}
	if err, isError := returnValues[len(returnValues)-1].Interface().(error); isError {
		slog.Error("an action returned an error", "error", err, "method", r.Method, "path", r.URL.Path)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	returned := returnValues[0].Interface()
	if result, isResult := returned.(action.Result); isResult && result != nil {
		result(w, r)
		return
	}
	value := reflect.ValueOf(returned)
	switch value.Kind() {
	case reflect.Invalid:
		return // a nil interface
	case reflect.Func, reflect.Pointer:
		if value.IsNil() {
			return
		}
	}
	if value.CanConvert(action.ResultType) {
		value.Convert(action.ResultType).Interface().(action.Result)(w, r)
		return
	}
	if handler, isHandler := returned.(http.Handler); isHandler {
		handler.ServeHTTP(w, r)
		return
	}
	slog.Error("an action returned a value that can't be sent", "type", value.Type().String(), "method", r.Method, "path", r.URL.Path)
	http.Error(w, "Internal Server Error", http.StatusInternalServerError)
}
