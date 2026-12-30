package response

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/gorilla/sessions"
	"github.com/nicklasjeppesen/going_internal/super/constants"
	"github.com/nicklasjeppesen/going_internal/super/route"
	"github.com/nicklasjeppesen/going_internal/super/session"
	. "github.com/nicklasjeppesen/going_internal/super/util"
)

//
//------------------------------------------------------------------------
// 					Response
//------------------------------------------------------------------------
//
// Response is responsible for generate output to a client
// It receive its input from the controller class, and return it to the user
//

// Struct to handle different kind of response, a controller can return.
//
// A Response is safe to share (apps typically keep one package-level
// instance): WithErrors and With never change the receiver, they return a
// new Response that carries the data for this one reply.
type Response struct {
	errorMessage map[string][]string
	flashData    map[string]string
}

func NewResponse() *Response {
	response := new(Response)
	response.errorMessage = map[string][]string{}
	response.flashData = map[string]string{}
	return response
}

// WithErrors adds validation errors to the response.
//
// Supported input types:
//   - map[string]string
//   - map[string][]string
//   - string
//
// A map[string]string is automatically converted to the internal
// map[string][]string representation, where each message becomes a
// single-element slice.
//
// Any other type will cause a panic.
func (response *Response) WithErrors(errors any) *Response {
	response = response.clone()
	switch e := errors.(type) {
	case map[string]string:
		parsedErrors := make(map[string][]string, len(e))

		for field, message := range e {
			parsedErrors[field] = []string{message}
		}

		response.errorMessage = parsedErrors

	case map[string][]string:
		response.errorMessage = e

	case string:
		response.errorMessage["error"] = []string{e}

	default:
		panic("WithErrors: unsupported error type")
	}

	return response
}

func (response *Response) With(data map[string]string) *Response {
	response = response.clone()
	response.flashData = data
	return response
}

// clone returns a copy, so per-request data never ends up on a shared Response.
func (response *Response) clone() *Response {
	c := NewResponse()
	maps.Copy(c.errorMessage, response.errorMessage)
	maps.Copy(c.flashData, response.flashData)
	return c
}

func (response *Response) ErrorMessage() map[string][]string {
	return response.errorMessage
}

func (response *Response) FlashData() map[string]string {
	return response.flashData
}

// Print a struct to Json
//
// if struct field has hidden:true tag, it will be ignored.
// if the type is is a struct that has a the method: ToJson, this method
// will be called by reflect before casting by Json.Marshal method
func (c *Response) PrintJson(_v any, httpStatusCode ...int) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if len(httpStatusCode) > 0 {
			w.WriteHeader(httpStatusCode[0])
		}
		if json.NewEncoder(w).Encode(HasJsonFunc(_v)) != nil {
			fmt.Fprintln(w)
		}
	}
}

func ToJSON(s any) (string, error) {
	b, err := json.Marshal(HasJsonFunc(s))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (c *Response) Print(_v any) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, _v)
	}
}

func (c *Response) Redirect(Url string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {

		if err := c.setSessionData(r, w); err != nil {
			fmt.Println("Error while saving session", err)
		}

		http.Redirect(w, r, Url, 302)
	}
}

// RedirectRoute redirects to a named route; Query and Fragment can be
// chained on it:
//
//	return Response.RedirectRoute("posts.show", post)
//	return Response.RedirectRoute("projects.archive", workspace).Fragment("papirkurv")
//	return Response.RedirectRoute("todos.show").Param("workspace", 4).Param("id", 17).Query("vis", "flyt")
//
// The URL is made when the redirect runs (the values may come later in the
// chain). An unknown name or a missing or extra value panics then, in the
// same request – the panic-recovery middleware turns it into a 500 – instead
// of sending the user to a broken link.
func (c *Response) RedirectRoute(name string, params ...any) RouteRedirect {
	return c.RedirectTo(route.To(name, params...))
}

// RedirectTo redirects to a route.Link, e.g. one a controller built with
// c.Route(...). Query and Fragment can be chained on it, as on RedirectRoute.
func (c *Response) RedirectTo(link route.Link) RouteRedirect {
	return func(w http.ResponseWriter, r *http.Request) {
		if probe, isProbe := w.(*linkProbe); isProbe {
			probe.link, probe.response = link, c
			return
		}
		c.Redirect(link.String())(w, r) // String panics on a wrong route
	}
}

// RouteRedirect is the reply of RedirectRoute: a plain
// func(http.ResponseWriter, *http.Request), so it can be returned wherever a
// controller returns one, with Param, Query and Fragment to change where it
// goes.
type RouteRedirect func(http.ResponseWriter, *http.Request)

// Param fills one placeholder of the redirect by name, as route.Link.Param:
// RedirectRoute("todos.show").Param("workspace", 4).Param("id", 17).
func (redirect RouteRedirect) Param(name string, value any) RouteRedirect {
	probe := redirect.probe()
	return probe.response.RedirectTo(probe.link.Param(name, value))
}

// Query adds a query string to the redirect: key/value pairs or a
// route.Query, as route.Link.Query.
func (redirect RouteRedirect) Query(pairs ...any) RouteRedirect {
	probe := redirect.probe()
	return probe.response.RedirectTo(probe.link.Query(pairs...))
}

// Fragment sets the part after "#" of the redirect, as route.Link.Fragment.
func (redirect RouteRedirect) Fragment(fragment string) RouteRedirect {
	probe := redirect.probe()
	return probe.response.RedirectTo(probe.link.Fragment(fragment))
}

// linkProbe asks a RouteRedirect for its link and response: RedirectTo's func
// fills it in instead of redirecting when it is passed as the writer.
type linkProbe struct {
	http.ResponseWriter // never used
	link                route.Link
	response            *Response
}

func (redirect RouteRedirect) probe() *linkProbe {
	probe := &linkProbe{}
	redirect(probe, nil)
	if probe.response == nil {
		panic("response: Param, Query and Fragment work only on a RouteRedirect made by RedirectRoute or RedirectTo")
	}
	return probe
}

func (c *Response) Back() func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {

		if err := c.setSessionData(r, w); err != nil {
			fmt.Println("Error while saving session", err)
		}

		referer := r.Referer()
		if referer == "" {
			referer = "/"
		}
		http.Redirect(w, r, referer, http.StatusSeeOther)
	}
}

func getSession(r *http.Request) *sessions.Session {
	return session.Get(r)
}

func (c *Response) setSessionData(request *http.Request, w http.ResponseWriter) error {

	session := getSession(request)
	// Setting error message
	if len(c.errorMessage) > 0 {
		session.Values[constants.Errors] = parseValueToSessions(c.errorMessage)
	}

	// setting flash message
	if len(c.flashData) > 0 {
		session.Values[constants.Flash] = parseValueToSessions(c.flashData)
	}

	// Setting values old
	inputs := GetInputs(request)
	session.Values[constants.Old] = parseValueToSessions(inputs)
	delete(session.Values, constants.OldIncomplete)

	// Save the session with the error messages
	save := func() error { return session.Save(request, w) }
	err := save()
	if err == nil {
		return nil
	}

	// The cookie has no room for all of it. The messages matter most, so the
	// longest texts of the form are left out first.
	session.Values[constants.OldIncomplete] = "true"
	err = saveShortest(session, constants.Old, inputs, save)
	if err != nil && len(c.errorMessage) > 0 {
		err = saveShortest(session, constants.Errors, c.errorMessage, save)
	}
	return err
}

// cookieRoom is more than the session cookie can hold: a browser takes 4096
// bytes, and encrypting and signing makes 9 bytes into 16.
const cookieRoom = 4096 * 9 / 16

// saveShortest saves the session with as many of the values under name as there
// is room for, the shortest first. A value is there whole or not at all: half a
// text would look like what the user wrote.
func saveShortest[T any](session *sessions.Session, name string, values map[string]T, save func() error) error {
	sizes := make(map[string]int, len(values))
	for field, value := range values {
		sizes[field] = len(parseValueToSessions(map[string]T{field: value})) - 1 // without one of the braces
	}
	fields := slices.SortedFunc(maps.Keys(values), func(first, second string) int {
		return cmp.Or(cmp.Compare(sizes[first], sizes[second]), cmp.Compare(first, second))
	})

	room := cookieRoom
	for key, other := range session.Values {
		if text, isText := other.(string); isText && key != name {
			room -= len(text)
		}
	}
	shortest := map[string]T{}
	for _, field := range fields {
		if room -= sizes[field]; room < 0 {
			break
		}
		shortest[field] = values[field]
	}

	// What else the cookie holds takes a little room too, so a few more may have
	// to go.
	for {
		session.Values[name] = parseValueToSessions(shortest)
		err := save()
		if err == nil || len(shortest) == 0 {
			return err
		}
		delete(shortest, fields[len(shortest)-1])
	}
}

func parseValueToSessions(value any) string {

	encodedValue, _ := json.Marshal(value)
	return string(encodedValue)

}

// GetInputs returns the submitted form fields, to show again as old input.
// Passwords, tokens and other secrets are left out: they would otherwise be
// stored in the session cookie and could be shown in the next page.
func GetInputs(r *http.Request) map[string]any {
	data := make(map[string]any)

	for key, values := range r.Form {
		if session.IsSensitive(key) {
			continue
		}
		for _, value := range values {
			data[key] = value
		}
	}
	return data
}
