package commands

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/nicklasjeppesen/going_internal/super/internal/routelist"
)

// newRoutedApp is an app that uses this Going, with this body of RegisterMaps.
func newRoutedApp(t *testing.T, registerMaps string) string {
	t.Helper()
	going, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	root := newCheckedApp(t, map[string]string{routesPackage + "/routes.go": `package route

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/nicklasjeppesen/going_internal/super/customrouter"
	"github.com/nicklasjeppesen/going_internal/super/middleware"
	"github.com/nicklasjeppesen/going_internal/super/request"
)

var _ = time.Minute
var _ = middleware.ByIP
var _ = os.Getenv

type PostController struct{}

func (controller *PostController) Index() http.HandlerFunc         { return nil }
func (controller *PostController) Show(id string) http.HandlerFunc { return nil }

func Login(next request.Handler) request.Handler { return next }

func RegisterMaps(mux *http.ServeMux) {
	fmt.Println("the app says something")
	router := customrouter.NewMyRouter()
` + registerMaps + `
	router.RegisterRoutes(mux)
}
`})
	module, err := os.ReadFile(filepath.Join(going, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	sums, err := os.ReadFile(filepath.Join(going, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	content := strings.Replace(string(module), "module "+goingModule, "module app", 1) +
		"\nrequire " + goingModule + " v0.0.0\nreplace " + goingModule + " => " + going + "\n"
	for name, content := range map[string]string{"go.mod": content, "go.sum": string(sums)} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func filesIn(t *testing.T, root string) string {
	t.Helper()
	var files []string
	err := filepath.Walk(root, func(path string, _ os.FileInfo, err error) error {
		files = append(files, path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(files, "\n")
}

// These run the real go command on a real app.
func TestListRoutes(t *testing.T) {
	for name, test := range map[string]struct {
		routes string
		wrong  string // the whole error, or "" when all is well
		prints string
	}{
		"with middleware": {
			routes: `
	router.Middleware(Login)
	router.Get("/posts/{id}", new(PostController), "Show").Name("posts.show")
	router.Post("/posts", http.NotFound).AddMiddleware(middleware.RateLimit(1, time.Minute, middleware.ByIP), Login)`,
			prints: `Middleware: Login

  METHOD  PATH         NAME        ACTION                     OWN MIDDLEWARE
  POST    /posts       -           http.NotFound              RateLimit(…) > Login
  GET     /posts/{id}  posts.show  route.PostController.Show  -

2 routes
`,
		},
		"settings from .env": {
			routes: `
	router.Get("/"+os.Getenv("LISTED_PATH"), http.NotFound)`,
			prints: `No shared middleware

  METHOD  PATH       NAME  ACTION         OWN MIDDLEWARE
  GET     /from-env  -     http.NotFound  -

1 route
`,
		},
		"no routes": {prints: "0 routes\n"},
		"a mistake in a route": {
			routes: `
	router.Get("/posts", new(PostController), "Idnex")`,
			wrong: "the app's routes can't be registered:\nthe app says something\n" +
				"customrouter: method \"Idnex\" not found on controller *route.PostController (check spelling and pointer receiver)",
		},
		"code that can't be built": {
			routes: `
	router.Get(1, http.NotFound)`,
			wrong: "the app's routes can't be registered:\n# app/internal/app/providers/route\n" +
				routesPackage + "/routes.go:29:13: cannot use 1 (untyped int constant) as string value in argument to router.Get",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := newRoutedApp(t, test.routes)
			if err := os.WriteFile(filepath.Join(root, ".env"), []byte("LISTED_PATH=from-env\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := filesIn(t, root)
			var output bytes.Buffer
			err := listRoutes(root, "", runGoWithOutput(root), &output)
			if test.wrong == "" && err != nil {
				t.Fatal(err)
			}
			if test.wrong != "" && (err == nil || err.Error() != test.wrong) {
				t.Errorf("got the error\n%v\nwant\n%s", err, test.wrong)
			}
			if output.String() != test.prints {
				t.Errorf("printed\n%s\nwant\n%s", output.String(), test.prints)
			}
			if after := filesIn(t, root); after != before {
				t.Errorf("the app's files changed from\n%s\nto\n%s", before, after)
			}
		})
	}
}

// fakeRoutes is a go command whose program writes these routes.
func fakeRoutes(t *testing.T, routes []routelist.Route) goTool {
	return func(args ...string) (string, error) {
		if args[0] == "list" {
			return "go: downloading something\napp/" + routesPackage, nil
		}
		overlay, err := os.ReadFile(args[2])
		if err != nil {
			t.Fatal(err)
		}
		program, err := os.ReadFile(regexp.MustCompile(`:"([^"]+)"`).FindStringSubmatch(string(overlay))[1])
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(program), `routes "app/`+routesPackage+`"`) {
			t.Errorf("the program imports another package:\n%s", program)
		}
		if routes == nil {
			return "", nil
		}
		file := regexp.MustCompile(`Setenv\("[A-Z_]+", "([^"]+)"\)`).FindStringSubmatch(string(program))[1]
		return "", routelist.Append(file, routes)
	}
}

func TestListRoutesWithText(t *testing.T) {
	root := newCheckedApp(t, map[string]string{routesPackage + "/routes.go": "package route\n"})
	run := fakeRoutes(t, []routelist.Route{
		{Method: "GET", Path: "/users", Name: "admin.users", Action: "admin.UserController.Index", Shared: []string{"Login"}},
		{Method: "POST", Path: "/posts", Name: "posts.store", Action: "controller.PostController.Store", Shared: []string{"Login"}, Own: []string{"RateLimit(…)"}},
		{Method: "GET", Path: "/health", Action: "controller.HealthController.Show"},
	})
	for text, want := range map[string]string{
		"":              "/posts /users /health",
		"/users":        "/users",
		"post /p":       "/posts",
		"posts.store":   "/posts",
		"usercontroll":  "/users",
		"login":         "/posts /users",
		"ratelimit":     "/posts",
		"nothing of it": "",
	} {
		var output bytes.Buffer
		err := listRoutes(root, text, run, &output)
		got := strings.Join(regexp.MustCompile(`(?m) /\w+`).FindAllString(output.String(), -1), "")
		if strings.TrimSpace(got) != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
		if (err != nil) != (want == "") {
			t.Errorf("%q: got the error %v", text, err)
		}
	}
}

func TestListRoutesInTheWrongPlace(t *testing.T) {
	run := func(args ...string) (string, error) { return "", errors.New("the go command was run") }
	for root, want := range map[string]string{
		t.TempDir(): "there is no go.mod here",
		newCheckedApp(t, map[string]string{"app.go": goodCode}): "there is no " + routesPackage + " here",
	} {
		if err := listRoutes(root, "", run, new(bytes.Buffer)); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("got the error %v, want %s", err, want)
		}
	}

	older := newCheckedApp(t, map[string]string{routesPackage + "/routes.go": "package route\n"})
	if err := listRoutes(older, "", fakeRoutes(t, nil), new(bytes.Buffer)); err == nil || !strings.Contains(err.Error(), "art update") {
		t.Errorf("an app on an older Going got the error %v", err)
	}
}
