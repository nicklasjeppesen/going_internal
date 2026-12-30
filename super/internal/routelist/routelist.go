// Package routelist brings an app's routes from the app to art route:list, which
// runs a small program that registers them (see the cli's commands). The router
// writes them to a file when the program asks for it. It is internal: apps never
// use it.
package routelist

import (
	"encoding/json"
	"errors"
	"io"
	"os"
)

// Variable is the environment variable with the file to write the routes to.
// Without it the router writes nothing.
const Variable = "GOING_ROUTE_LIST"

// Route is one route as it is shown.
type Route struct {
	Method string
	Path   string
	Name   string // "" when it has none
	Action string // what answers, e.g. "controller.PostController.Show"

	// The names of the middlewares a request goes through, outermost first: those
	// of the router and its groups, and then the route's own.
	Shared []string
	Own    []string
}

// Append writes the routes of one router after those already in the file.
func Append(file string, routes []Route) error {
	opened, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return errors.Join(json.NewEncoder(opened).Encode(routes), opened.Close())
}

// Read is every route in the file.
func Read(file string) ([]Route, error) {
	opened, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer opened.Close()

	var all []Route
	for decoder := json.NewDecoder(opened); ; {
		var routes []Route
		if err := decoder.Decode(&routes); err == io.EOF {
			return all, nil
		} else if err != nil {
			return nil, err
		}
		all = append(all, routes...)
	}
}
