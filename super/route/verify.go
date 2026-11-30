package route

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/template/parse"
)

// Checker finds route names that do not exist, and calls with the wrong
// number of values, in an app's templates and Go code – so a broken link is a
// failing test instead of a 500 (or a 404) in production.
//
// Routes maps every route name to its number of placeholders. When it is nil,
// the checker uses the routes registered so far (register the app's routes
// first: building the router names them, e.g. routes.Web(customrouter.NewMyRouter())).
//
// What it checks:
//   - templates: {{route "name" …}}
//   - Go code: route.URL / route.MustURL / route.To("name", …), the
//     BaseController method controller.Route("name", …) and the methods
//     RedirectRoute("name", …) and GetURL("name", …). URL, MustURL, To and
//     Route of another imported package are left alone.
//
// Only calls whose name is a string literal are checked. The number of values
// is checked when it can be known: when every value is a literal (a number,
// a string, true/false/nil), it must match the placeholders exactly. A
// variable or field may be a model that fills several placeholders, so with
// one, fewer values are fine. More values than placeholders is an error in a
// template; in Go code a variable may also be a route.Query that fills none,
// so there only more literal values than placeholders is an error.
// route.Query{…} and (query …) are never counted.
type Checker struct {
	Routes map[string]int
}

// VerifyTemplates checks the templates under dir (*.tmpl, *.template and
// *.html) against the registered routes. See Checker.
//
//	func TestRoutesInViews(t *testing.T) {
//		routes.Web(customrouter.NewMyRouter()) // naming the routes registers them
//		if err := route.VerifyTemplates("../resources/views"); err != nil {
//			t.Fatal(err)
//		}
//	}
func VerifyTemplates(dir string) error { return Checker{}.Templates(dir) }

// VerifyGoFiles checks the Go files under dir against the registered routes.
// See Checker.
func VerifyGoFiles(dir string) error { return Checker{}.GoFiles(dir) }

// VerifyRouteNames checks a list of route uses (name → number of values given)
// against the registered routes, e.g. for names an app collects itself.
func VerifyRouteNames(uses map[string]int) error {
	checker := Checker{}
	var problems []string
	names := make([]string, 0, len(uses))
	for name := range uses {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		literal := make([]bool, uses[name])
		for index := range literal {
			literal[index] = true // counts are exact
		}
		if problem := checker.check(name, routeUse{literal: literal}); problem != "" {
			problems = append(problems, problem)
		}
	}
	return joinProblems(problems)
}

// routeFields is the number of placeholders of name, or false if unknown.
func (checker Checker) routeFields(name string) (int, bool) {
	count, _, known := checker.routeFieldNames(name)
	return count, known
}

// routeFieldNames is the number of placeholders of name and, when the route
// is registered (not only counted in Checker.Routes), their names.
func (checker Checker) routeFieldNames(name string) (int, []string, bool) {
	if checker.Routes != nil {
		count, ok := checker.Routes[name]
		return count, nil, ok
	}
	path, ok := Lookup(name)
	if !ok {
		return 0, nil, false
	}
	fields := Fields(path)
	return len(fields), fields, true
}

// check returns a problem description, or "". literal[i] says whether value i
// is a literal; spread is a Go call with "args...".
// routeUse is how a call gives a route its values, as far as the source shows.
type routeUse struct {
	literal               []bool   // per value in path order: is it a literal?
	spread                bool     // Go "args..."
	variablesMayBeQueries bool     // Go code, where a variable may be a route.Query
	names                 []string // placeholders given by name with .Param("name", …)
	namesUnknown          bool     // a .Param name is not a literal
	problems              []string // found in the chain itself, e.g. a name given twice
}

func (checker Checker) check(name string, use routeUse) string {
	fields, fieldNames, ok := checker.routeFieldNames(name)
	if !ok {
		return fmt.Sprintf("unknown route %q%s", name, checker.suggest(name))
	}
	if len(use.problems) > 0 {
		return fmt.Sprintf("route %q: %s", name, strings.Join(use.problems, "; "))
	}
	if fieldNames != nil {
		for _, given := range use.names {
			if !contains(fieldNames, given) {
				return fmt.Sprintf("route %q has no placeholder {%s} (it has %v)", name, given, fieldNames)
			}
		}
	}
	if use.spread || use.namesUnknown {
		return ""
	}
	fields -= len(use.names)
	given, literals := len(use.literal), 0
	for _, isLiteral := range use.literal {
		if isLiteral {
			literals++
		}
	}
	byName := ""
	if len(use.names) > 0 {
		byName = fmt.Sprintf(" besides %v given by name", use.names)
	}
	switch {
	case fields < 0:
		return fmt.Sprintf("route %q has %d placeholder(s) but gets %d by name", name, fields+len(use.names), len(use.names))
	case literals == given && given != fields:
		// Only literals: the count is exact.
		return fmt.Sprintf("route %q has %d placeholder(s)%s but gets %d value(s)", name, fields, byName, given)
	case literals > fields:
		// More literal values than placeholders, whatever the variables are.
		return fmt.Sprintf("route %q has %d placeholder(s)%s but gets at least %d value(s)", name, fields, byName, literals)
	case given > fields && !use.variablesMayBeQueries:
		// In a template a query is written (query …), which is not counted, so
		// every value fills at least one placeholder.
		return fmt.Sprintf("route %q has %d placeholder(s)%s but gets %d value(s)", name, fields, byName, given)
	}
	// A variable may be a model that fills several placeholders, a value
	// that fills one, or (in Go code) a route.Query that fills none: its type
	// is not known here.
	return ""
}

// suggest names routes that look like name, for the error message.
func (checker Checker) suggest(name string) string {
	var known []string
	if checker.Routes != nil {
		for routeName := range checker.Routes {
			known = append(known, routeName)
		}
	} else {
		for _, info := range List() {
			known = append(known, info.Name)
		}
	}
	prefix := name
	if lastDot := strings.LastIndex(name, "."); lastDot >= 0 {
		prefix = name[:lastDot+1]
	}
	var similar []string
	for _, knownName := range known {
		if prefix != name && strings.HasPrefix(knownName, prefix) {
			similar = append(similar, knownName)
		}
	}
	if len(similar) == 0 {
		return ""
	}
	sort.Strings(similar)
	if len(similar) > 8 {
		similar = append(similar[:8], "…")
	}
	return " (did you mean one of " + strings.Join(similar, ", ") + "?)"
}

func joinProblems(problems []string) error {
	if len(problems) == 0 {
		return nil
	}
	return errors.New("route check failed:\n  " + strings.Join(problems, "\n  "))
}

// ---- templates ----

// Templates checks the {{route …}} calls in the templates under dir.
func (checker Checker) Templates(dir string) error {
	var problems []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !isTemplateFile(path) {
			return nil
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		problems = append(problems, checker.templateText(path, string(text))...)
		return nil
	})
	if err != nil {
		problems = append(problems, err.Error())
	}
	return joinProblems(problems)
}

func isTemplateFile(path string) bool {
	return strings.HasSuffix(path, ".tmpl") || strings.HasSuffix(path, ".template") || strings.HasSuffix(path, ".html")
}

// TemplateText checks one template's text; name is used in messages.
func (checker Checker) TemplateText(name, text string) error {
	return joinProblems(checker.templateText(name, text))
}

func (checker Checker) templateText(name, text string) []string {
	rootTree := parse.New(name)
	rootTree.Mode = parse.SkipFuncCheck
	treeSet := map[string]*parse.Tree{}
	if _, err := rootTree.Parse(text, "", "", treeSet); err != nil {
		return []string{fmt.Sprintf("%s: %v", name, err)}
	}

	var problems []string
	names := make([]string, 0, len(treeSet))
	for treeName := range treeSet {
		names = append(names, treeName)
	}
	sort.Strings(names)
	for _, treeName := range names {
		tree := treeSet[treeName]
		if tree.Root == nil {
			continue
		}
		walkTemplate(tree.Root, func(command *parse.CommandNode) {
			if len(command.Args) < 2 {
				return
			}
			if function, ok := command.Args[0].(*parse.IdentifierNode); !ok || function.Ident != "route" {
				return
			}
			routeName, ok := command.Args[1].(*parse.StringNode)
			if !ok {
				return // name is not a literal: cannot be checked
			}
			var literal []bool
			for _, argument := range command.Args[2:] {
				if isTemplateQuery(argument) {
					continue // (query …) is the query string, not a placeholder
				}
				literal = append(literal, isTemplateLiteral(argument))
			}
			if problem := checker.check(routeName.Text, routeUse{literal: literal}); problem != "" {
				location, _ := tree.ErrorContext(command)
				problems = append(problems, location+": "+problem)
			}
		})
	}
	return problems
}

func isTemplateLiteral(node parse.Node) bool {
	switch node.(type) {
	case *parse.StringNode, *parse.NumberNode, *parse.BoolNode, *parse.NilNode:
		return true
	}
	return false
}

// isTemplateQuery is true for a (query …) argument.
func isTemplateQuery(node parse.Node) bool {
	pipe, isPipe := node.(*parse.PipeNode)
	if !isPipe || len(pipe.Cmds) == 0 || len(pipe.Cmds[0].Args) == 0 {
		return false
	}
	function, isIdentifier := pipe.Cmds[0].Args[0].(*parse.IdentifierNode)
	return isIdentifier && function.Ident == "query"
}

// walkTemplate calls fn for every command in the tree.
func walkTemplate(node parse.Node, visit func(*parse.CommandNode)) {
	switch typed := node.(type) {
	case nil:
	case *parse.ListNode:
		if typed == nil {
			return
		}
		for _, child := range typed.Nodes {
			walkTemplate(child, visit)
		}
	case *parse.ActionNode:
		walkTemplate(typed.Pipe, visit)
	case *parse.PipeNode:
		if typed == nil {
			return
		}
		for _, command := range typed.Cmds {
			walkTemplate(command, visit)
		}
	case *parse.CommandNode:
		visit(typed)
		for _, argument := range typed.Args {
			walkTemplate(argument, visit)
		}
	case *parse.ChainNode:
		walkTemplate(typed.Node, visit)
	case *parse.IfNode:
		walkBranch(&typed.BranchNode, visit)
	case *parse.RangeNode:
		walkBranch(&typed.BranchNode, visit)
	case *parse.WithNode:
		walkBranch(&typed.BranchNode, visit)
	case *parse.TemplateNode:
		walkTemplate(typed.Pipe, visit)
	}
}

func walkBranch(branch *parse.BranchNode, visit func(*parse.CommandNode)) {
	walkTemplate(branch.Pipe, visit)
	if branch.List != nil {
		walkTemplate(branch.List, visit)
	}
	if branch.ElseList != nil {
		walkTemplate(branch.ElseList, visit)
	}
}

// ---- Go code ----

const routeImport = "github.com/nicklasjeppesen/going_internal/super/route"

// GoFiles checks the route-name calls in the Go files under dir (vendor,
// testdata and hidden directories are skipped).
func (checker Checker) GoFiles(dir string) error {
	var problems []string
	fileSet := token.NewFileSet()
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			directoryName := entry.Name()
			if path != dir && (directoryName == "vendor" || directoryName == "testdata" || directoryName == "node_modules" || strings.HasPrefix(directoryName, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, err := parser.ParseFile(fileSet, path, nil, parser.SkipObjectResolution)
		if err != nil {
			problems = append(problems, err.Error())
			return nil
		}
		problems = append(problems, checker.goFile(fileSet, file)...)
		return nil
	})
	if err != nil {
		problems = append(problems, err.Error())
	}
	return joinProblems(problems)
}

// GoSource checks one Go file's source; filename is used in messages.
func (checker Checker) GoSource(filename, source string) error {
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, filename, source, parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	return joinProblems(checker.goFile(fileSet, file))
}

func (checker Checker) goFile(fileSet *token.FileSet, file *ast.File) []string {
	// Local names of the imported packages: true for the packages whose
	// URL/MustURL take a route name, false for every other package.
	packageNames := map[string]bool{}
	dotImport := false
	for _, importSpec := range file.Imports {
		path, _ := strconv.Unquote(importSpec.Path.Value)
		takesNames := path == routeImport
		name := filepath.Base(path)
		if importSpec.Name != nil {
			name = importSpec.Name.Name
		}
		if name == "." {
			dotImport = dotImport || takesNames
			continue
		}
		packageNames[name] = takesNames
	}
	inRoutePackage := file.Name.Name == "route"

	allowBareNames := dotImport || inRoutePackage
	var problems []string
	checked := map[*ast.CallExpr]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || checked[call] {
			return true
		}
		base, chain := routeChain(call, packageNames, allowBareNames)
		if base == nil {
			return true
		}
		checked[base] = true
		for _, link := range chain {
			checked[link] = true
		}
		routeName, ok := base.Args[0].(*ast.BasicLit)
		if !ok || routeName.Kind != token.STRING {
			return true
		}
		name, err := strconv.Unquote(routeName.Value)
		if err != nil {
			return true
		}
		use := routeUse{spread: base.Ellipsis.IsValid(), variablesMayBeQueries: true}
		for _, argument := range base.Args[1:] {
			if isGoQuery(argument) {
				continue // route.Query{…} is the query string, not a placeholder
			}
			use.literal = append(use.literal, isGoLiteral(argument))
		}
		for _, link := range chain {
			if link.Fun.(*ast.SelectorExpr).Sel.Name != "Param" || len(link.Args) != 2 {
				continue
			}
			key, isLiteral := link.Args[0].(*ast.BasicLit)
			if !isLiteral || key.Kind != token.STRING {
				use.namesUnknown = true
				continue
			}
			paramName, _ := strconv.Unquote(key.Value)
			if contains(use.names, paramName) {
				use.problems = append(use.problems, fmt.Sprintf("Param gives {%s} twice", paramName))
			}
			use.names = append(use.names, paramName)
		}
		if problem := checker.check(name, use); problem != "" {
			problems = append(problems, fileSet.Position(base.Pos()).String()+": "+problem)
		}
		return true
	})
	return problems
}

// chainMethods are the Link / RouteRedirect methods a call may be chained with.
var chainMethods = map[string]bool{"Param": true, "Query": true, "Fragment": true, "String": true, "URL": true}

// routeChain unwraps call, e.g. route.To("x", 1).Param("id", 2).String(),
// into the call that takes the route name (route.To("x", 1)) and the chained
// method calls on it, outermost first. base is nil when call is not one.
func routeChain(call *ast.CallExpr, packageNames map[string]bool, allowBareNames bool) (base *ast.CallExpr, chain []*ast.CallExpr) {
	for current := call; ; {
		if len(current.Args) > 0 && takesRouteName(current.Fun, packageNames, allowBareNames) {
			return current, chain
		}
		selector, isSelector := current.Fun.(*ast.SelectorExpr)
		if !isSelector || !chainMethods[selector.Sel.Name] {
			return nil, nil
		}
		inner, isCall := selector.X.(*ast.CallExpr)
		if !isCall {
			return nil, nil
		}
		chain = append(chain, current)
		current = inner
	}
}

func takesRouteName(callee ast.Expr, packageNames map[string]bool, allowBareNames bool) bool {
	switch typed := callee.(type) {
	case *ast.SelectorExpr:
		switch typed.Sel.Name {
		case "RedirectRoute", "GetURL":
			return true
		case "URL", "MustURL", "To":
			// route.URL / route.MustURL / route.To; not another package's.
			receiver, ok := typed.X.(*ast.Ident)
			if !ok {
				return false
			}
			return packageNames[receiver.Name]
		case "Route":
			// controller.Route (BaseController); not a package's Route.
			receiver, ok := typed.X.(*ast.Ident)
			if !ok {
				return false
			}
			_, isPackage := packageNames[receiver.Name]
			return !isPackage
		}
	case *ast.Ident:
		return allowBareNames && (typed.Name == "URL" || typed.Name == "MustURL" || typed.Name == "To")
	}
	return false
}

// isGoQuery is true for a route.Query{…} (or Query{…}) argument.
func isGoQuery(expression ast.Expr) bool {
	composite, isComposite := expression.(*ast.CompositeLit)
	if !isComposite {
		return false
	}
	switch typed := composite.Type.(type) {
	case *ast.SelectorExpr:
		return typed.Sel.Name == "Query"
	case *ast.Ident:
		return typed.Name == "Query"
	}
	return false
}

func isGoLiteral(expression ast.Expr) bool {
	switch typed := expression.(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		return typed.Name == "nil" || typed.Name == "true" || typed.Name == "false"
	case *ast.UnaryExpr:
		return isGoLiteral(typed.X)
	}
	return false
}
