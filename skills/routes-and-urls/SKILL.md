---
name: routes-and-urls
description: Adds routes and builds every address from Going's named routes — web.go and groups, route parameters by position, nesting under a parent (a tenant or workspace), route.MustURL/route.To in models, RedirectRoute/c.Route with .Param/.Query/.Fragment in controllers, {{route}} in templates, and the test that checks them. Use when adding or changing a route, a link, a redirect or a URL.
---

# Routes and URLs

Going's docs: `.agents/skills/writing-going-apps/scripts/going-docs.sh route` (and `customrouter`) and the
README's "Named routes and URLs".

## Routes

- Web routes are in `internal/routes/web.go`: `webrouter.Get/Post(path, new(PostController), "Show").Name("posts.show")`.
  A part with its own prefix and middleware is a group, `webrouter.Group("/admin").Middleware(requireAdmin)`
  (groups nest and inherit middleware; see `web.go` and `api.go`); per-route middleware with `.AddMiddleware(…)`.
  A group's middleware is for all its routes, also those added before `.Middleware(…)`, so a route that must be open
  goes on another group. `Addprefix` works on the routes already there too.
- **See what a route goes through** with `art route:list` (v0.1.33): method, path, name, action and middleware,
  outermost first. `art route:list admin` shows only the routes with the text in one of them, such as a part of the
  path, a controller or a middleware. Run it after a change of routes or middleware, to see that a route that needs a
  login is under the login's middleware. It names the middleware only: what `AuthMiddleware` lets through without a
  login (`publicRoutes`) is in the middleware itself. Routes put on the `http.ServeMux` directly aren't shown.
- `router.Resource("/posts", new(PostController))` adds the CRUD routes the controller has. `Only` and `Except` limit
  them, in any order.
- **Every route has a name**, `area.action` (`posts.index`, `posts.show`, `posts.comments.store`).
- Go 1.22 mux patterns: `/{$}` is the exact root, `{id}` a path value. `/` alone matches every address without a route
  of its own.
- Plain HTML forms only send GET and POST, so a form-driven delete is `POST …/delete` (or your app's word for it).
- Things that belong to a parent (a team, a project, a tenant) live under it, `/teams/{team}/posts/{id}`, and are
  looked up inside it (see `auth-and-security`).

## Action parameters

- **An action gets its path values as parameters, in the order of the route's fields**:
  `func (c *PostController) Show(r Request, team, id int64)` for `/teams/{team}/posts/{id}`.
- Going matches path values to the action's number and text parameters **by position, not by name** (Go keeps no
  parameter names at runtime), so `(r, id int64)` there would get the team as `id`. Every integer type works.
- **The app doesn't start with a route that can't work** (v0.1.30): an action that takes another number of values than
  the path has (take them all, or none and read them with `r.Param("id")`), a parameter or a return value the router
  doesn't know, or a hook with `Only`/`Except` for an action the controller doesn't have. The message lists every
  mistake with its file and line, and a test that calls `RegisterRoutes` shows them too.
- An action returns a `Result`, an `error` (logged, and answered 500 without its text), or both; `nil` means that it
  has written the answer itself.
- One action can't serve two routes with different fields: split it (`Index` and `Show`, or a second controller).
- A before-action gets no parameters: it reads the value by name (`r.R.PathValue("id")`, or `r.ParamInt64`).
- Query values: `r.Param("q")`, `r.ParamInt(…)`, `r.ParamInt64(…)`, `r.PageNumber()`.

## URLs: named routes

Like Rails' `post_path(post)` and Laravel's `route('posts.show', $post)`: every address is built from a route's
name, never put together from strings (`"/posts/" + id`, `{{.URL}}/edit`, `printf "/posts/%d"`, `+ "?…"`,
`+ "#…"`).

- **Models** implement `route.Params` (`RouteParams() map[string]any`, like `to_param`): `{"team": post.TeamID,
  "id": post.Id}`. Their `URL()` is `route.MustURL("posts.show", post)`; with a query string or an anchor it is a
  chain, `route.To("posts.show", post).Query("tab", "comments").Fragment("new").String()`.
- **Controllers** redirect with `Response.RedirectRoute("posts.show", post)`, chaining
  `.Query("tab", "comments")` and `.Fragment("comment-7")`; with a model, with the values in the route's order, or by
  name (`RedirectRoute("posts.show").Param("team", 4).Param("id", 17)`). An address they need as text is
  `c.Route("posts.show", post).Fragment("comment-7").String()`.
- **Templates** use `{{route "posts.edit" .Post}}`, with values as arguments in the route's order
  (`{{route "comments.destroy" .TeamID .ID}}`) and `(query "page" 2)` for a query string; an anchor is plain text
  after it.
- `RedirectRoute` builds its URL when the redirect runs, so a mistake the check below can't see is a 500 in that
  request. `route.URL` returns `(string, error)` where you want to handle it, such as for a value from the user: `..` and
  `.` are errors (from v0.1.31), since a browser would go to another address.
- `internal/tests/routes/route_names_test.go` runs `route.VerifyGoFiles` and `route.VerifyTemplates`: an unknown
  name, an unknown `.Param` name or a wrong number of values fails the tests instead of panicking on a page. A route
  that exists only behind a feature flag is named through a variable, so the static check skips it.
- Store paths, not whole addresses, when a thing can move (e.g. an activity line): rebuild the address when you show
  it.
