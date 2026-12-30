# going_internal
Goings internal packages and code

## The art CLI

An app builds `art` from its own `cmd/cli/art`, and the commands come from this module. Run it from the app's root.

```sh
art key:encryption            # put a random key in DB_ENCRYPTION_KEYS in .env; stops when there already is one
art key:encryption --rotate   # put a new key first and keep the old ones, which still decrypt
art update                    # newest Going in go.mod, art again with its commands, and the general skills
art update v0.1.24            # a given version
art skills:update             # only the general skills of the app's Going version, in .agents/skills
art check                     # the format, go vet and every test, showing only what is wrong
art route:list [text]         # every route with its middleware, or those with the text in them
```

`art update` also changes the version of Going the app itself runs on, since both come from this module. An app whose
`art` doesn't have the command yet gets it with:

```sh
go get github.com/nicklasjeppesen/going_internal@latest && go mod tidy && go install ./cmd/cli/art
```

### Skills

`skills/` has the general skills: how a coding agent (and a person) builds an app on this version of Going. They are
changed here, together with the code they describe, and an app gets those of the version in its `go.mod` with
`art skills:update`. `art update` does it too, when the app has them already. They are written to `.agents/skills` and
linked from `.claude/skills`, and `.agents/going-skills.json` remembers what was written (commit it), so:

- an app's own skills, with other names, are never touched;
- a general skill that was changed in the app stops the update before anything is written. Move the change to a skill of
  the app's own, and use `art skills:update --force` to replace the file. `art update` still updates Going;
- a skill that is no longer in Going is removed, unless it was changed in the app.

Nothing about one app, and no path on one computer, belongs in `skills/`. Release notes for apps go in
`skills/upgrading-going/SKILL.md`.

## Named routes and URLs

Never build a path by hand. Give routes a name and ask for the URL by name,
like Rails' path helpers (`post_path(@post)`) or Laravel's
`route('posts.show', $post)`.

```go
ws := router.Group("/workspace/{workspace}")
ws.Get("/opslag/{id}", posts, "Show").Name("posts.show")
```

### Making a URL

`route.URL` needs no router instance, so models, controllers and templates
can all use it. A name works as soon as `.Name(...)` has run – before
`RegisterRoutes` – and a name used by two routes panics right there, at
startup. The path is split up once when it is named, so making a URL is a
lookup and a join. A wrong name, a missing value or a
value too many is an error – never an empty or half-filled link.

```go
import "github.com/nicklasjeppesen/going_internal/super/route"

route.URL("posts.show", 1, 4)                                   // "/workspace/1/opslag/4", nil
route.URL("posts.show", map[string]any{"workspace": 1, "id": 4}) // by name, any order
route.MustURL("posts.show", post)                                // panics on an error
```

Values are filled by name from models and maps, then by position (in path
order) for the placeholders left. Values are path-escaped.

**Query strings.** A value too many is an error, so a query string is asked
for explicitly with `route.Query` (keys sorted, values escaped, a slice gives
the key once per element, a nil value leaves the key out):

```go
route.URL("posts.index", workspace, route.Query{"side": 2, "tag": []string{"a", "b"}})
// "/workspace/1/opslag?side=2&tag=a&tag=b"
```

In a template: `{{route "posts.index" .Workspace (query "side" 2)}}`. An
anchor is plain text after it: `{{route "posts.show" .Post}}#kommentar-7`.

**Building a link step by step.** `route.To` starts a link; `Param`, `Query`
and `Fragment` chain on it, and `String` finishes it (it panics on a mistake,
like `MustURL`; `URL` returns the error instead). A link is a value: each
method returns a new one.

```go
route.To("todos.show", todo).Query("vis", "flyt").Fragment("kommentarer").String()
// "/workspace/4/opgaver/17?vis=flyt#kommentarer"
```

The placeholders are filled by a model, by values in path order, or by name
with `Param` (one name and value per call, any order) – or a mix, where the
names come first and the values in path order fill the rest:

```go
route.To("todos.show", todo).Query("vis", "flyt")
route.To("todos.show", 4, 17).Fragment("tjekliste")
route.To("todos.show").Param("workspace", 4).Param("id", 17).Fragment("tjekliste")
route.To("todos.show", 17).Param("workspace", 4)
```

`Query` takes key/value pairs or a `route.Query`. Every `Param` name must be a
placeholder of the route, and no placeholder may be missing.

**In controllers.** Every controller that embeds `customrouter.BaseController`
has `Route`, which is `route.To` without the import:

```go
url := controller.Route("posts.show", post).Fragment("kommentar-7").String()
```

**Model binding.** A model that implements `route.Params` fills the
placeholders by name; one that implements `route.Key` stands for a single
placeholder when passed by position:

```go
func (p Post) RouteParams() map[string]any {
	return map[string]any{"workspace": p.BucketID, "id": p.ID}
}

func (w Workspace) RouteParams() map[string]any { return map[string]any{"workspace": w.ID} }
func (p Post) RouteKey() any                    { return p.ID }

route.URL("posts.show", post)          // "/workspace/3/opslag/7"
route.URL("posts.show", workspace, 7)  // workspace by name, id by position
route.URL("posts.index", workspace)    // "/workspace/3/opslag"
```

Every value a model gives must be a placeholder of the route
(`route.URL("posts.index", post)` is an error: `{id}` is not in that path).
A value that would lead to another address, such as `..`, is an error too.

**Templates.** The core template function `route` takes the same arguments.
A wrong route fails the render (a 500), it never prints an empty `href`:

```html
<a href="{{route "posts.show" .Post}}">{{.Post.Title}}</a>
<a href="{{route "posts.show" .Workspace.ID .Post.ID}}">…</a>
```

**Redirects.**

```go
return Response.RedirectRoute("posts.show", post)
return Response.RedirectRoute("projects.archive", workspace).Fragment("papirkurv") // /workspace/4/arkiv#papirkurv
return Response.RedirectRoute("todos.show", todo).Query("vis", "flyt")             // /workspace/4/opgaver/17?vis=flyt
return Response.RedirectRoute("todos.show").Param("workspace", 4).Param("id", 17).Fragment("filer") // /workspace/4/opgaver/17#filer
return Response.RedirectTo(controller.Route("posts.show", post).Fragment("top"))
```

The result is a plain `func(http.ResponseWriter, *http.Request)`, so a
controller returns it as usual. The URL is made when the redirect runs (the
values may come later in the chain); a wrong route panics then, in the same
request (the panic-recovery middleware turns it into a 500). The older `router.GetURL(name, params...)` still works; it now
logs why it returns `""`.

### Resource routes

`Resource` registers the CRUD routes for the actions a controller has
(methods `Index`, `Create`, `Store`, `Show`, `Edit`, `Update`, `Destroy`):

```go
router.Resource("/posts", postController).Name("posts")
```

| Method | Path               | Action  | Name            |
|--------|--------------------|---------|-----------------|
| GET    | `/posts`           | Index   | `posts.index`   |
| GET    | `/posts/new`       | Create  | `posts.create`  |
| POST   | `/posts`           | Store   | `posts.store`   |
| GET    | `/posts/{id}`      | Show    | `posts.show`    |
| GET    | `/posts/{id}/edit` | Edit    | `posts.edit`    |
| PUT    | `/posts/{id}`      | Update  | `posts.update`  |
| DELETE | `/posts/{id}`      | Destroy | `posts.destroy` |

Segments, methods and the placeholder name can be changed, e.g. for Danish
URLs and plain HTML forms (which only GET and POST):

```go
ws.Resource("/opslag", board).Name("board").
	Segments("ny", "rediger").                          // /opslag/ny, /opslag/{id}/rediger
	Action(customrouter.ActionUpdate, "POST", "").      // POST /opslag/{id}
	Action(customrouter.ActionDestroy, "POST", "slet"). // POST /opslag/{id}/slet
	Except(customrouter.ActionIndex)                    // or Only(...)
// Param("post") would give /opslag/{post}
```

### Listing routes

`art route:list` shows every route of the app with its middleware, in the order a request goes through it:

```
$ art route:list posts
Middleware: LoggingMiddleware > CsrfMiddleware > AuthMiddleware

  METHOD  PATH         NAME         ACTION                           OWN MIDDLEWARE
  GET     /posts       posts.index  controller.PostController.Index  -
  POST    /posts       posts.store  controller.PostController.Store  RateLimit(…)

2 routes
```

Without a text it shows all of them. It runs `RegisterMaps` in `internal/app/providers/route`; the app isn't
started. Routes added to the app's `http.ServeMux` directly (`/assets/`, Swagger) are not shown. In Go code:

```go
route.Fprint(os.Stdout, router.Routes()) // every route on the router, before RegisterRoutes
route.Fprint(os.Stdout, route.List())    // the named routes registered so far
```

```
METHOD  PATH                                NAME
GET     /workspace/{workspace}/opslag/{id}  posts.show
```

### Checking route names in a test

`route.VerifyTemplates` and `route.VerifyGoFiles` find unknown route names and
calls with the wrong number of values – in templates (`{{route "…" …}}`) and
in Go code (`route.URL`, `route.MustURL`, `route.To`, `controller.Route`,
`RedirectRoute`, `GetURL`, found with `go/ast`) – so a broken link is a
failing test:

```go
func TestRouteNames(t *testing.T) {
	routes.Web(customrouter.NewMyRouter()) // naming the routes registers them

	if err := route.VerifyTemplates("../resources/views"); err != nil {
		t.Fatal(err)
	}
	if err := route.VerifyGoFiles(".."); err != nil {
		t.Fatal(err)
	}
}
```

```
route check failed:
  board/show.tmpl:12:15: unknown route "board.shw" (did you mean one of board.edit, board.show?)
  controllers/board.go:40:9: route "board.show" has 2 placeholder(s) but gets 1 value(s)
```

The Go check follows chains: in
`RedirectRoute("todos.show").Param("workspace", 4).Param("id", 17)` the
`Param` names count as given placeholders, and a name the route does not have
is reported. Only calls whose route name is a string literal are checked. When every value
is a literal the count must match exactly. A variable may be a model that
fills several placeholders, so with one only too many values is reported – in
Go code only too many *literal* values, since a variable there may also be a
`route.Query`. `route.Query{…}` and `(query …)` are never counted. To check without registering, pass
the names yourself: `route.Checker{Routes: router.RouteNames()}.Templates(dir)`.
