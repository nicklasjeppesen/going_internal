package commands

import (
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// action is what a generated controller method takes and which view it shows.
type action struct {
	takesID  bool
	view     string
	hasTitle bool // the app's base.tmpl can't be rendered without a Title
}

// generateController runs make:controller in an empty app and returns the
// name of the file it made and its content.
func generateController(t *testing.T, name string, withResource bool) (string, []byte) {
	t.Helper()
	before := resource
	resource = withResource
	t.Cleanup(func() { resource = before })
	return generatedFile(t, func() { CreateController(ControllerCmd, []string{name}) })
}

// generatedFile runs generate in an empty app and returns the name of the
// controller file it made and its content.
func generatedFile(t *testing.T, generate func()) (string, []byte) {
	t.Helper()
	t.Chdir(t.TempDir())
	dir := filepath.Join("internal", "app", "http", "controller")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	generate()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d files, want 1", len(entries))
	}
	content, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	return entries[0].Name(), content
}

// controllerActions reads the methods of the controller type receiver.
func controllerActions(t *testing.T, content []byte, receiver string) map[string]action {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "controller.go", content, 0)
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]action{}
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok {
			continue
		}
		pointer, ok := function.Recv.List[0].Type.(*ast.StarExpr)
		if !ok || pointer.X.(*ast.Ident).Name != receiver {
			t.Errorf("%s is not a method of *%s", function.Name.Name, receiver)
		}
		var found action
		for _, parameter := range function.Type.Params.List {
			for _, name := range parameter.Names {
				found.takesID = found.takesID || name.Name == "id"
			}
		}
		ast.Inspect(function.Body, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			if called, ok := call.Fun.(*ast.Ident); ok && called.Name == "View" {
				found.view, _ = strconv.Unquote(call.Args[0].(*ast.BasicLit).Value)
				found.hasTitle = passesTitle(call.Args[1])
			}
			return true
		})
		actions[function.Name.Name] = found
	}
	return actions
}

// passesTitle tells whether a view's params are a literal with a Title.
func passesTitle(params ast.Expr) bool {
	literal, ok := params.(*ast.CompositeLit)
	if !ok {
		return false
	}
	return slices.ContainsFunc(literal.Elts, func(element ast.Expr) bool {
		key, ok := element.(*ast.KeyValueExpr).Key.(*ast.BasicLit)
		return ok && key.Value == `"Title"`
	})
}

func checkFormatted(t *testing.T, content []byte) {
	t.Helper()
	formatted, err := format.Source(content)
	if err != nil {
		t.Fatal(err)
	}
	if string(formatted) != string(content) {
		t.Error("the generated file is not formatted with gofmt")
	}
}

func TestMakeResourceControllerHasEveryAction(t *testing.T) {
	want := map[string]action{
		"Index":   {view: "post.index", hasTitle: true},
		"Create":  {view: "post.create", hasTitle: true},
		"Store":   {view: "post.index", hasTitle: true},
		"Show":    {view: "post.show", takesID: true, hasTitle: true},
		"Edit":    {view: "post.edit", takesID: true, hasTitle: true},
		"Update":  {view: "post.show", takesID: true, hasTitle: true},
		"Destroy": {view: "post.index", takesID: true, hasTitle: true},
	}
	// The views are named the same however the name was typed.
	for _, name := range []string{"post", "Post", "POST"} {
		t.Run(name, func(t *testing.T) {
			fileName, content := generateController(t, name, true)
			if fileName != "post_controller.go" {
				t.Errorf("the file is %s, want post_controller.go", fileName)
			}
			if got := controllerActions(t, content, "PostController"); !maps.Equal(got, want) {
				t.Errorf("got  %v\nwant %v", got, want)
			}
			checkFormatted(t, content)
		})
	}
}

// A controller has only CRUD actions, also without --resource.
func TestMakeControllerHasOnlyIndex(t *testing.T) {
	_, content := generateController(t, "Page", false)
	actions := controllerActions(t, content, "PageController")
	if names := slices.Collect(maps.Keys(actions)); !slices.Equal(names, []string{"Index"}) {
		t.Errorf("got the actions %v, want only Index", names)
	}
	checkFormatted(t, content)
}

// The file and the documented route are the same however the name was typed.
func TestMakeAPIControllerNamesAreLowerCase(t *testing.T) {
	_, want := generatedFile(t, func() { createAPIController(ControllerAPICmd, []string{"post"}) })
	for _, route := range []string{"// @Router /posts [get]", "// @Router /posts/{id} [delete]"} {
		if !strings.Contains(string(want), route) {
			t.Errorf("%q is missing", route)
		}
	}
	for _, name := range []string{"post", "Post", "POST"} {
		t.Run(name, func(t *testing.T) {
			fileName, content := generatedFile(t, func() { createAPIController(ControllerAPICmd, []string{name}) })
			if fileName != "post_controller.go" {
				t.Errorf("the file is %s, want post_controller.go", fileName)
			}
			if string(content) != string(want) {
				t.Errorf("make:apicontroller %s differs from make:apicontroller post:\n%s", name, content)
			}
		})
	}
}
