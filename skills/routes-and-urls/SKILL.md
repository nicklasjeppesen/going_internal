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
- Going gotcha (v0.1.26): a route's path, and the path its name stands for, is fixed when it is added, so
  `router.Addprefix("/x")` only affects routes added after it. Use `Group`, never a prefix set on a router after
  its routes.
- **Every route has a name**, `area.action` (`posts.index`, `posts.show`, `posts.comments.store`).
- Go 1.22 mux patterns: `/{$}` is the exact root, `{id}` a path value.
- Plain HTML forms only send GET and POST, so a form-driven delete is `POST …/delete` (or your app's word for it).
- Things that belong to a parent (a team, a project, a tenant) live under it, `/teams/{team}/posts/{id}`, and are
  looked up inside it (see `auth-and-security`).

## Action parameters

- **An action gets its path values as parameters, in the order of the route's fields**:
  `func (c *PostController) Show(r Request, team, id int64)` for `/teams/{team}/posts/{id}`.
- Going matches path values to the action's number and text parameters **by position, not by name** (Go keeps no
  parameter names at runtime), so `(r, id int64)` there would get the team as `id`. Every integer type works.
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
  request. `route.URL` returns `(string, error)` where you want to handle it.
- `internal/tests/routes/route_names_test.go` runs `route.VerifyGoFiles` and `route.VerifyTemplates`: an unknown
  name, an unknown `.Param` name or a wrong number of values fails the tests instead of panicking on a page. A route
  that exists only behind a feature flag is named through a variable, so the static check skips it.
- Store paths, not whole addresses, when a thing can move (e.g. an activity line): rebuild the address when you show
  it.
