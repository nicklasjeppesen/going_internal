package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	groups "github.com/nicklasjeppesen/going_internal/super/cli/groups"
	"github.com/nicklasjeppesen/going_internal/super/internal/routelist"

	"github.com/spf13/cobra"
)

// routesPackage is where an app has RegisterMaps, which registers its routes.
const routesPackage = "internal/app/providers/route"

// RouteListCmd shows the app's routes and the middleware each goes through.
var RouteListCmd = &cobra.Command{
	GroupID: groups.ProjectGroup.ID,
	Use:     "route:list [text]",
	Short:   "Show every route with its middleware - ex. route:list or route:list admin",
	Long: `Show the app's routes: method, path, name, what answers, and the middleware a
request goes through, outermost first. Routes with the same middleware are shown
together, with it above them. What a route has of its own is in the last column.

With a text, only the routes with it in one of these are shown, e.g. a part of the
path, a controller or a middleware. RateLimit(…) is a middleware RateLimit made.

It runs RegisterMaps in internal/app/providers/route, as the app's tests do. The
app isn't started. Routes added to the app's http.ServeMux directly, such as the
files in /assets/, are not Going's and are not shown.`,
	Args:         cobra.MaximumNArgs(1),
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		return listRoutes(".", strings.Join(args, ""), runGoWithOutput("."), cmd.OutOrStdout())
	},
}

// routeProgram registers the app's routes, and the router writes them to the
// file. A mistake in the routes is a panic with a text that says what to do, so
// only that is printed.
const routeProgram = `package main

import (
	"fmt"
	"net/http"
	"os"

	"github.com/joho/godotenv"

	routes %q
)

func main() {
	defer func() {
		if mistake := recover(); mistake != nil {
			fmt.Fprintln(os.Stderr, mistake)
			os.Exit(1)
		}
	}()
	_ = godotenv.Load()
	os.Setenv(%q, %q)
	routes.RegisterMaps(http.NewServeMux())
}
`

func listRoutes(root, text string, run goTool, output io.Writer) error {
	routes, err := appRoutes(root, run)
	if err != nil {
		return err
	}
	shown := slices.DeleteFunc(routes, func(route routelist.Route) bool { return !routeHas(route, text) })
	if len(shown) == 0 && text != "" {
		return fmt.Errorf("no route has %q in its path, name, action or middleware", text)
	}
	return printRoutes(shown, output)
}

// appRoutes are the routes of the app in root. The program that finds them is
// only shown to the go command (its -overlay), so nothing is written in the app.
func appRoutes(root string, run goTool) ([]routelist.Route, error) {
	for _, needed := range []string{"go.mod", routesPackage} {
		if _, err := os.Stat(filepath.Join(root, needed)); err != nil {
			return nil, fmt.Errorf("there is no %s here: run art route:list from the root of an app with it, as the template has", needed)
		}
	}
	// The last line: the go command may say what it downloads before it.
	importPath, err := run("list", "./"+routesPackage)
	if err != nil {
		return nil, fmt.Errorf("%s can't be read:\n%s", routesPackage, importPath)
	}
	importPath = importPath[strings.LastIndex(importPath, "\n")+1:]
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	folder, err := os.MkdirTemp("", "going-routes")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(folder)

	list, program, overlay := filepath.Join(folder, "routes.json"), filepath.Join(folder, "main.go"), filepath.Join(folder, "overlay.json")
	replaced, err := json.Marshal(map[string]map[string]string{
		"Replace": {filepath.Join(absoluteRoot, "cmd", "going_route_list", "main.go"): program},
	})
	if err != nil {
		return nil, err
	}
	content := fmt.Sprintf(routeProgram, importPath, routelist.Variable, list)
	if err := errors.Join(os.WriteFile(program, []byte(content), 0o600), os.WriteFile(overlay, replaced, 0o600)); err != nil {
		return nil, err
	}

	if printed, err := run("run", "-overlay", overlay, "./cmd/going_route_list"); err != nil {
		return nil, fmt.Errorf("the app's routes can't be registered:\n%s", strings.TrimSuffix(printed, "\nexit status 1"))
	}
	routes, err := routelist.Read(list)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("the app's version of Going can't list its routes: art update gets a newer one")
	}
	return routes, err
}

// routeHas reports whether the text is in one of the things shown for the route,
// in upper or lower case.
func routeHas(route routelist.Route, text string) bool {
	fields := slices.Concat([]string{route.Method + " " + route.Path, route.Name, route.Action}, route.Shared, route.Own)
	return slices.ContainsFunc(fields, func(field string) bool {
		return strings.Contains(strings.ToLower(field), strings.ToLower(text))
	})
}

// printRoutes writes the routes in one table for each set of shared middleware,
// in the order the app registers them, and by path in each.
func printRoutes(routes []routelist.Route, output io.Writer) error {
	const arrow = " > "
	var order []string
	tables := map[string][]routelist.Route{}
	for _, route := range routes {
		shared := strings.Join(route.Shared, arrow)
		if _, found := tables[shared]; !found {
			order = append(order, shared)
		}
		tables[shared] = append(tables[shared], route)
	}

	for _, shared := range order {
		if shared == "" {
			fmt.Fprint(output, "No shared middleware\n\n")
		} else {
			fmt.Fprintf(output, "Middleware: %s\n\n", shared)
		}
		rows := tables[shared]
		slices.SortStableFunc(rows, func(first, second routelist.Route) int {
			return strings.Compare(first.Path+" "+first.Method, second.Path+" "+second.Method)
		})
		table := tabwriter.NewWriter(output, 0, 4, 2, ' ', 0)
		fmt.Fprintln(table, "  METHOD\tPATH\tNAME\tACTION\tOWN MIDDLEWARE")
		for _, route := range rows {
			fmt.Fprintf(table, "  %s\t%s\t%s\t%s\t%s\n", route.Method, route.Path, orDash(route.Name), route.Action, orDash(strings.Join(route.Own, arrow)))
		}
		if err := table.Flush(); err != nil {
			return err
		}
		fmt.Fprintln(output)
	}
	plural := "s"
	if len(routes) == 1 {
		plural = ""
	}
	_, err := fmt.Fprintf(output, "%d route%s\n", len(routes), plural)
	return err
}

func orDash(text string) string {
	if text == "" {
		return "-"
	}
	return text
}
