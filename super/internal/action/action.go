// Package action knows what a controller action may look like: which
// parameters the router can fill in, and what it can answer with. The request
// package calls actions by it, and the router checks them by it when the app
// starts, so the two never disagree. It is internal: apps never use it.
package action

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
)

// Result is what an action normally returns: a func that writes the answer.
type Result = func(http.ResponseWriter, *http.Request)

// ResultType is the type of Result.
var ResultType = reflect.TypeFor[Result]()

var (
	handlerType = reflect.TypeFor[http.Handler]()
	errorType   = reflect.TypeFor[error]()
	requestType = reflect.TypeFor[*http.Request]()
)

// Kind is what a parameter of an action gets.
type Kind int

const (
	Unsupported     Kind = iota // nothing the router has
	ResponseWriter              // the http.ResponseWriter
	HTTPRequest                 // the *http.Request
	Request                     // request.Requestbase
	RequestBody                 // request.RequestBodybase[T], with the body read into a T
	SignedInteger               // the next value of the path, as a number
	UnsignedInteger             // the next value of the path, as a number that isn't negative
	Text                        // the next value of the path
)

// KindOf is what a parameter of this type gets. The request package's types are
// known by name, since it imports this package.
func KindOf(parameter reflect.Type) Kind {
	switch {
	case parameter.Name() == "ResponseWriter":
		return ResponseWriter
	case parameter == requestType:
		return HTTPRequest
	case strings.HasPrefix(parameter.Name(), "RequestBodybase["):
		return RequestBody
	case strings.HasPrefix(parameter.Name(), "Requestbase"):
		return Request
	}
	switch parameter.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return SignedInteger
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return UnsignedInteger
	case reflect.String:
		return Text
	}
	return Unsupported
}

// PathValues is how many of its parameters the action gets from the path.
func PathValues(signature reflect.Type) int {
	count := 0
	for index := range signature.NumIn() {
		switch KindOf(signature.In(index)) {
		case SignedInteger, UnsignedInteger, Text:
			count++
		}
	}
	return count
}

// Check reports a parameter the router can't fill in, or a return value it
// can't answer with. signature is the type of the action, a func.
func Check(signature reflect.Type) error {
	for index := range signature.NumIn() {
		parameter := signature.In(index)
		if KindOf(parameter) != Unsupported {
			continue
		}
		if parameter.Kind() == reflect.Pointer && KindOf(parameter.Elem()) == Request {
			return fmt.Errorf("parameter %d is a %s: take a %s, or add the route with HandleGet, HandlePost, …", index+1, parameter, parameter.Elem())
		}
		return fmt.Errorf("parameter %d is a %s: an action takes the request (Requestbase or RequestBodybase[T]), "+
			"an http.ResponseWriter, an *http.Request, and whole numbers and text from the path", index+1, parameter)
	}

	switch signature.NumOut() {
	case 0:
		return nil
	case 1:
		if canAnswer(signature.Out(0)) || signature.Out(0) == errorType {
			return nil
		}
	case 2:
		if canAnswer(signature.Out(0)) && signature.Out(1) == errorType {
			return nil
		}
	}
	returned := make([]string, signature.NumOut())
	for index := range returned {
		returned[index] = signature.Out(index).String()
	}
	return fmt.Errorf("it returns %s, which can't be sent: return a func(http.ResponseWriter, *http.Request) such as "+
		"Response.Print(…) or Response.PrintJson(…), an http.Handler, an error, or one of the first two and an error",
		strings.Join(returned, " and "))
}

// canAnswer reports whether a value of this type can be sent as the answer. An
// interface such as any can hold one that can, which is first known when the
// action has run.
func canAnswer(returned reflect.Type) bool {
	return returned.ConvertibleTo(ResultType) || returned.Implements(handlerType) || returned.Kind() == reflect.Interface
}
