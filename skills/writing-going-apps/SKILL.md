---
name: writing-going-apps
description: Builds and changes application code in an app made from the Going template — locating the installed Going version's docs, the layers (rows, rich models, controllers), where things live, resource controllers and before-actions, dependency injection, and the end-to-end recipe for a new feature. Use when adding features, pages, controllers, models or any backend code, and before using a Going API.
---

# Writing Going apps

This and the other general skills come with Going and are replaced by `art skills:update`: never edit them in an app.
What is special for the app is in its own skill (`project-rules` in the template). Read that too: where the two
disagree, the app's own wins.

## 1. Consult the installed Going docs

The app runs on `github.com/nicklasjeppesen/going_internal` (the version is in `go.mod`). Going ships its docs as
a README and Go package comments, not Markdown guides. Check them before using or changing a Going API, and never
guess an API from Laravel, Rails or another Go framework:

```sh
.agents/skills/writing-going-apps/scripts/going-docs.sh          # version, folder, README and packages
.agents/skills/writing-going-apps/scripts/going-docs.sh route    # go doc -all for one package
```

| Topic | Package |
| --- | --- |
| App, TLS, start-up | `app` |
| Named routes and URLs | `route` (also the README) |
| Router, groups, controllers, before-actions, container | `customrouter` |
| Requests, pagination, responses | `request`, `response`, `result` |
| Middleware (CSRF, rate limiting, security headers) | `middleware`, `security` |
| ORM rows, relations, transactions, pagination | `db`, `db/relationship`, `db/schema` |
| Domain events and the outbox | `events`, `events/outbox` |
| Jobs, at an interval or at fixed times | `jobs` |
| Logging and its settings | `logging` (written with the standard `log/slog`) |
| Validation | `validation` |
| Templates | `view/template` |
| Websockets | `socket`, `channels` |
| The `art` CLI | `cli` |

Going behaviour apps have been bitten by is listed under "Going gotchas" in `database-and-models`,
`auth-and-security` and `templates-and-frontend`.

The template's sample code follows these skills: copy from `models/user` (model + `doc.go`), `forms`,
`controller/auth` (CRUD-only controllers), `home_controller.go` (Loader and before/after actions) and
`internal/tests`.

## 2. Layers

After 37signals' "Vanilla Rails is plenty": there are no services, repositories, commands or read interfaces.

- **Rows** (`internal/app/models/db`, like `user.go`) are Going ORM rows with their relations. They may carry their
  identity (`RouteParams`, a caption) and callbacks that keep the row itself right (`BeforeSave`), but no other rules.
- A **model** is a row plus behaviour (and shared mixins when several models need the same behaviour), in
  `internal/app/models/<area>` (package `<area>model`). Its methods change it and record domain events; a method
  returns false (and records nothing) when nothing changes. The model **saves itself**: `Add`/`Save`/`Delete(ctx,
  events)` write the row and `events.PublishAll(ctx, model.ReleaseEvents()...)` in one `db.Transaction`. The
  publisher is always a parameter, never global.
- **Reads are plain functions in the model package that return the model** (`postmodel.Find(ctx, id)`,
  `postmodel.Recent(ctx, 20)`). One type both changes and shows a thing: templates call its methods like fields
  (`{{.PublishedOn}}`). Methods a template calls repeatedly remember their answer.
- **Behaviour belongs in the model, not the controller**, so two actions share one rule. Shared behaviour is a
  mixin (an embedded struct); behaviour only one model has stays its methods.
- **The outside world** (disk, mail, outside APIs, crypto, and any raw SQL) lives in `internal/app/infrastructure`
  behind a small interface in `internal/app/contracts`, bound in the container and passed to the model as a
  parameter. The model calls it and passes its rules in; infrastructure never imports a model.
- Imports go one way: rows, `support` and `forms` ← models ← `helper` (presentation) ← listeners ← the container ←
  controllers. Models never import `helper`; `forms` never imports models or HTTP.
- A big model gets its own package with its behaviour split over small files by kind (`publishing.go`,
  `archive.go`, …).
- Each model package gets a `doc.go`: what it is, where to start, and what to watch out for. Read it before
  changing the package, and add the pitfall you hit.
- There is no `internal/app/service`: `internal/tests/architecture` fails if one (or `repositories`, `commands`)
  appears.

### Where things live

| Thing | Location |
| --- | --- |
| Routes | `internal/routes/web.go` (pages and groups), `api.go` (the `/api` group), `socket.go` (hubs); the web middleware group in `internal/app/providers/route/routeservice.go` |
| ORM rows and relations | `internal/app/models/db/` |
| Rich models and their reads | `internal/app/models/<area>/` |
| A model's form | `internal/app/forms/` (`<Model>Form`); other request structs in `internal/app/http/requests/` |
| Controllers | `internal/app/http/controller/`, an area with several in its own folder (`controller/auth`) |
| Domain events / listeners | `internal/app/events/<area>` / `internal/app/events/listeners` |
| Outside world and raw SQL | `internal/app/infrastructure/` behind `internal/app/contracts/` |
| Presentation helpers | `internal/app/helper/` |
| Background jobs | `internal/app/jobs/` (`RegisterJobs` in `base.go`) |
| Websocket hubs | `internal/app/http/hubs/` |
| DI container, routes, custom rules, view functions | `internal/app/providers/` (`container`, `route`, `rule`, `view`) |
| Migrations | `internal/database/migrations/scripts/` |
| Views, CSS/JS, validation messages | `internal/resources/` (`views/`, `assets/`, `rules/rules.json`) |
| Tests | `internal/tests/`, mirroring `internal/app/` |

The template has no `events`, `helper` or `http/requests` yet: create a folder when the first thing that belongs
there arrives, in the place above, not before.

### Dependency injection

Going's container (`providers/container`) registers **interfaces** for what comes from outside
(`events.Publisher`, a file storage, a mailer, a logger), never models or concrete structs. A model function that
needs one takes it as a parameter; a job resolves it from the container (`customrouter.Resolve[T](container)`).

Going makes a **new controller instance per request** when it is registered as `new(X), "Action"`, and calls its
`Loader` with the types it asks for, so fields set there and by a before-action belong to that one request:
`func (c *X) Loader(events events.Publisher) *X { c.events = events; c.AddBeforeAction(c.setPost).Only("Show");
return c }`. A method value (`x.Action`) shares one instance — never keep request state in its fields. A controller
that neither publishes, stores files nor has a before-action has no Loader. Reads are model calls, never injected.

## 3. Controllers

- Controllers embed `ControllerBase` and return `Result` (`func(http.ResponseWriter, *http.Request)`). Render with
  `View("area.page", Params{…})` (the `{{ define }}` name), JSON with `Response.PrintJson(v)`, redirects with
  `Response.RedirectRoute(…)` or `Response.Back()`, errors with `Fail.StatusNotFound(…)` etc.
- **Only CRUD actions** (`Index`, `Create`, `Store`, `Show`, `Edit`, `Update`, `Destroy`). Anything else is a new
  controller for that resource (`PostPublicationController.Store`, `MailTodoController.Store`,
  `InvitationResendController.Store`) with its own routes. There are no exceptions.
- **Only HTTP**: read the request, call the model, render or redirect; keep actions short (~30 lines). No exported
  non-action functions in a controller package; business work is the model's, reading a form is `forms`/`requests`,
  presentation is `helper`, the outside world is `infrastructure`. A method belongs to the controller that uses it;
  helpers shared within a controller folder are plain functions.
- **Action signatures** are injected by the router: `(r Request)`, `(r RequestBody[T])`, route parameters **by
  position** (`func (c *X) Show(r Request, id int64)` for `/{id}`), or nothing (see `routes-and-urls`).
- **Before-actions find the thing** (like Rails' `before_action :set_post`): in `Loader`,
  `c.AddBeforeAction(c.setPost).Only("Show", "Update")`; `setPost` reads the id, stores the thing on the controller
  and answers 404 itself when it is missing; a before-action returns `false` to stop (`c.AddAfterAction(fn)` runs after; see `home_controller.go`). Every action that uses what it
  sets must be in its `Only(...)`, or the field is nil and the request panics. A before-action that several
  controllers share is an embedded struct (a concern) in its own file, `mixin_<name>.go`.
- Never add methods to `ControllerBase` for business logic; it holds only the shared HTTP plumbing (answers such
  as `NotFoundOr(err)` and `ServerError(err)` are plain functions next to it).
- Controller packages dot-import `controller`, so a controller in `controller/admin` can't reuse a name the
  `controller` package has (`DashboardController`): the build fails with "already declared through dot-import".
- Calls from your own JS send `X-Requested-With: fetch` and get JSON with a status (204, or 422 with errors).

## 4. Adding a feature (end-to-end)

Each step names the skill with the details. What to ask first, how to split a wish into parts and how to check it are in
`building-features`.

1. **Migration** (`database-and-models`): `art make:migration <name>`, or
   `internal/database/migrations/scripts/YYYYMMDDHHMMSS_<name>.sql`, with `-- +up` and `-- +down`.
2. **ORM row** in `internal/app/models/db/` (`art make:model <Name>` or copy `user.go`).
3. **Model** (`database-and-models`): row + methods that record domain events, saved by the model itself; reads are
   plain functions in the model package.
4. **Form** (`validation-and-forms`): `forms.<Model>Form` with every rule as a tag.
5. **Controller** (above): validate, find, call the model, redirect. Side effects (mail, push, activity) are
   listeners (`events-and-jobs`).
6. **Route** (`routes-and-urls`): next to its area, `.Name("area.action")`, and every link built from that name.
7. **Template, CSS, JS** (`templates-and-frontend`).
8. **Auth** (`auth-and-security`): login, permissions, who may see it.
9. **Tests** (`testing-going-apps`), then build, vet and test, and open the page.
10. **doc.go** for a new model package, and the README for a user-visible feature.

## 5. Style

- Descriptive variable and receiver names (`post`, `user`, `list`, not `p`, `u`, `l`; `ctx` is fine).
- No types inside functions: declare structs at package level with a comment (also for JSON decoding; no
  anonymous `var x struct{…}` / `[]struct{…}`).
- Interface checks are written `var _ contracts.Mailer = (*SMTPMailer)(nil)` with a comment saying why.
- Never copy a value over another through pointers (`*post = *New(row)`): embedded behaviour points at the model it
  was made for. Set the fields instead.
- Comments say why, not what.
