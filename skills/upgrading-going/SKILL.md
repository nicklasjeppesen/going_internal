---
name: upgrading-going
description: Upgrades an app made from the Going template to a new release of the Going framework (github.com/nicklasjeppesen/going_internal), or tries an unreleased change through a local replace — reading what changed, applying it, dropping work-arounds the release fixed, and verifying. Use when asked to upgrade, update or bump Going / going_internal.
---

# Upgrading Going

Changes to the framework itself, and to the general skills, are made in its own repository
(`github.com/nicklasjeppesen/going_internal`), never from an app. `../going_internal` below is a checkout of it.

## 1. Record the current version

```sh
go list -m -f '{{.Version}}{{if .Replace}} (replaced by {{.Replace.Path}}){{end}}' github.com/nicklasjeppesen/going_internal
```

## 2. Bump it, with its skills

```sh
art update vX.Y.Z    # or without a version: the newest. go.mod, go.sum, art itself and the general skills
```

An `art` from before v0.1.27 doesn't update the skills: run `art skills:update` yourself that one time.

An `art` without `update`: `go get github.com/nicklasjeppesen/going_internal@vX.Y.Z && go mod tidy && go install ./cmd/cli/art`.

The skills are those of the version in the app's `go.mod`, so they never describe something the app doesn't have. No
skill is written when a general one was changed in the app, and the files are listed (Going is updated all the same):
move what is the app's own to the app's own skill (`project-rules` in the template), and run
`art skills:update --force`. Never use `--force` before you have read the differences. Skills with other names are never
touched.

To try an unreleased change, point at the local checkout while you work:

```
replace github.com/nicklasjeppesen/going_internal => ../going_internal
```

**Never commit or deploy a local `replace`.** Remove it and `go get` the released tag first.

## 3. Read what changed

The release notes below come with the new skills. For the details, read the new version itself:

- `.agents/skills/writing-going-apps/scripts/going-docs.sh` (README and packages of the installed version);
- `git -C ../going_internal log --oneline vOLD..vNEW` and the diff of the packages
  the app uses;
- `going-docs.sh <package>` (`go doc -all`) for each changed package.

## 4. Apply it

1. `go build ./...` shows every changed signature; fix each one.
2. Search the app (`internal/`, `main.go`, `cmd/`) for changed APIs and behaviour.
3. Read what changed in the skills (`git diff .agents/skills`): drop a work-around in the app that the release fixed.
   Write a new pitfall you hit in the app's own skill, and suggest it for the general one if every app can hit it.
4. Update the version where it is named: `AGENTS.md` and the app's own skill.

Release notes from earlier upgrades:

- v0.1.16: `Response.With`/`WithErrors` return a copy, so the shared `Response` no longer leaks between requests;
  `HasMany.Attach` works like `Save`.
- v0.1.17: path values fill every integer type (`int64` ids).
- v0.1.18: named routes (`route.MustURL`, `route.To`, `RedirectRoute(…).Param/.Query/.Fragment`, `c.Route`,
  `{{route}}`, `VerifyGoFiles`/`VerifyTemplates`); `Paginate(page, perPage)` with `r.PageNumber()`/`r.Paginated`
  (the old `Pagination(r, n)` is gone); a failed SQL read no longer stops the server.
- v0.1.19: casts `JSON`, `Nullable`, `Enum` and your own
  `Cast`; `bool` and `time.Time` columns; `WhereNull`/`WhereNotNull`; `Err()` after `First()`/`Get()`;
  `Update()`/`Delete()` on a loaded row only use its id; NULL stays NULL through an `Update()`; filters
  work on `HasOne` and `WherePivotIn` keeps the other pivot filters. To check in the app:
  - reading a column into another field type (`int32`, a slice) now panics instead of being skipped: use a cast;
  - a nil pointer to a plain value is `null` in `ToJson()`, not `""`;
  - an own `IDrivers` needs `Clone`, `ReadError_`, `WhereNull_` and `WhereNotNull_`.
- v0.1.20: encrypted columns (`Encrypted`, `BlindIndex`, `WhereEncrypted`); callbacks on rows (`BeforeSave`,
  `BeforeCreate`, `BeforeUpdate`, `BeforeDelete`); `-- +up`/`-- +down` in migrations, `art migrate:rollback` and
  `art migrate:status`. To check in the app:
  - test helpers and scripts that run the migration files themselves would run `-- +down` too: use Going's `Migrate`,
    as `internal/tests/testdb` does;
  - `art migrate` exits with an error code when a migration fails, so a deploy script can stop there;
  - a row method already called `BeforeSave` (or one of the others) now runs, and fails the write when it isn't a
    `func(context.Context) error`;
  - a comment line in a migration that is only `-- +word` is read as a marker;
  - an own `IDrivers` needs `Rollback` and `MigrationStatus`.
- v0.1.21 (PostgreSQL only): times are written, compared and read in UTC; `art` works without the app importing
  `lib/pq`; `DB_PORT` is read. To check in the app:
  - rows already in `TIMESTAMP` columns were stored in local time (`updated_at` in the app's zone, `created_at` in the
    server's) and aren't changed. If those zones weren't UTC, convert them once, with the app stopped and a backup
    taken, and ask before you do it on a real database:
    `UPDATE posts SET updated_at = updated_at AT TIME ZONE 'Europe/Copenhagen' AT TIME ZONE 'UTC'`;
  - `TIMESTAMPTZ` columns were always right, but are now read in UTC: add `.In(location)` where a time is shown;
  - a local `time.Time` saved in a `DATE` column gives the date in UTC, which can be the day before;
  - a wrong `DB_PORT` in `.env` was ignored before and is used now. A port written in `DB_HOST` still wins.
- v0.1.22 (security, upgrade every app): the app never signs with an empty `APP_KEY`, and `HashPassword` takes
  passwords of any length. To check in the app:
  - `app.Start()` stops when `APP_KEY` is missing or a comment. An `.env` copied from an older `example.env` has the
    comment `# used to authenticate the user` as its key: set a real one (`openssl rand -hex 32`) in every environment
    **before** you deploy. Never print the key when you check it;
  - a password over 72 bytes was stored as an empty hash, so the user can't log in. Find them with
    `SELECT id, email FROM users WHERE password = ''`, and let them choose a new password.
- v0.1.23: soft delete (`SoftDelete`, `WithDeleted`, `OnlyDeleted`, `Restore`, `ForceDelete`); `WhereGroup`/`OrGroup`;
  jobs at fixed times (`At: jobs.Daily("03:00")`); `LOG_FORMAT`, `LOG_LEVEL` and `DB_SLOW_QUERY_MS`; `Update()` writes
  only changed columns; a panic in a job no longer stops the app. To check in the app:
  - every `.Or(`: it now belongs only to the condition right before it, and was an alternative to all of them;
  - `OrderBy`, `Where` and the like with anything but a column name (`"name DESC"`, `"COUNT(*)"`, `"LOWER(name)"`) now
    fail the query. Search for them: the build doesn't show it;
  - `Update()` on a row that is gone returns `sql.ErrNoRows` instead of nil;
  - a misspelt `With("…")` is now an error in `Err()`;
  - `Delete()` on a query follows `Limit`, `OffSet` and `OrderBy`;
  - `CreateJob` returns an error without an `Interval` or an `At`;
  - a `deleted_at` the app filters on itself: change `Nullable` to `SoftDelete` and drop the filters;
  - a timer or a cron library used for a nightly job: use `At`;
  - an own `IDrivers` needs `BeginGroup_`, `EndGroup_` and `SetScope_`.
- v0.1.24: a panic in a websocket hub no longer stops the app, and errors from hub handlers are logged as
  `websocket handler failed`. To check in the app: remove logging of errors a handler also returns, and keep secret
  values out of their text.
- v0.1.25 (only `art`): `art key:encryption [--rotate]` puts a key in `DB_ENCRYPTION_KEYS` in `.env` without printing it,
  and `art update [version]` updates Going and installs `art` again.
- v0.1.26 (only `art`): `make:controller` names views with a dot (`post.index`), and gives every view a `Title`. With
  `--resource` it makes all seven actions, with the `id` where there is one; without, `Index` instead of `Home`. File
  names are lower case, also in `make:apicontroller`. To check in the app: controllers made with an older `art` that
  still have `View("post/index")` or a `destroy` in lower case.
- v0.1.27 (only `art`): the general skills come with Going, and `art skills:update` puts those of the app's version in
  `.agents/skills`. `art update` does it too from now on. The first time in an app that has them already, it
  stops at the ones that differ: see step 2.
- v0.1.28 (only `art` and the skills): `art check` runs the format check, `go vet` and every test, and shows only what is
  wrong. The new skill `building-features` is the way from a wish to a checked feature. To do in the app:
  - list `building-features` first under "Skills" in `AGENTS.md`, and `art check` under "Commands";
  - without a test that opens every page, copy `internal/tests/http/pages` from the template. It needs the app's router
    from `internal/app/providers/route` (`WebRouter`, called `mapwebRoute` before) and `testdb`.
- v0.1.29: many fixes in the ORM. `BelongsTo` reads in the transaction, each parent has its own `Pivots`,
  `OrderByPivot` works, `Attach` takes pivot values, a relation can be built on another one, `With` works on any number
  of rows, `Select` takes parameters, and two `art migrate` at once wait for each other on PostgreSQL. To check in the
  app:
  - every `Delete()` and `ForceDelete()` on a query without conditions is now an error: add
    `Where("id", ">", 0)` where the whole table is meant;
  - on SQLite times are written and compared in UTC. Show them with `.In(location)`, and see the note on `DATE` columns
    under v0.1.21. Rows written in local time have an offset such as `+01:00` in the text. They are read right, but
    compared and sorted wrongly by the database until they are converted, once, with a backup taken, and ask before you
    do it on a real database:
    `UPDATE posts SET updated_at = strftime('%Y-%m-%d %H:%M:%f+00:00', updated_at) WHERE updated_at LIKE '%+01:00'`
    (for each time column and offset, `+02:00` in the summer);
  - a value that doesn't fit its field gives an empty field and an error in `Err()` and the log, not a panic;
  - rows from `WithTx(tx).Get()` belong to the transaction, and can't be written after it has ended;
  - `Paginate` with a size under 1 gives one row per page;
  - `SetRelationshipHolder` replaces what was loaded, where it added to it before;
  - `relationship.CallerMethodName` is gone: a relation finds its own name;
  - an own `IDrivers` needs `IsLimited_`, `Rebind_` and `ParseTime_`.
- v0.1.30: the router. The app no longer starts with a route that can't work (see `routes-and-urls`): run the tests, and
  fix what the message lists. The worst was an action that takes only the last value of `/posts/{post}/comments/{id}`: it
  got the post. Fixed too: `error`, `http.HandlerFunc` and `RedirectRoute(…)` as an action's return type, `{path...}` as
  a value, a controller given by value (`HomeController{}`) lost its hooks, preflight questions reach `middleware.Cors`,
  and an answer may take as long as it needs while the client takes it. To check in the app:
  - a group's middleware is now also for the routes added before `.Middleware(…)`, and `Addprefix` for routes already
    added: move a route that was open on purpose out of the group, and remove an `Addprefix` that did nothing;
  - `Resource(…).Except(…)` no longer turns on what `Only(…)` left out;
  - `Resource("/posts", PostController{})`, a controller given by value, now also gets the routes of its methods with a
    pointer receiver (`func (c *PostController) Destroy`), which were left out before. Look for controllers without
    `new(…)` or `&`, and leave out with `Except(…)` what must not be reached;
  - a group in a group gets the slash it lacks: `Group("/api").Group("v1")` is `/api/v1`, where it was `/apiv1`. Write
    the prefix as one text if the address must stay, `Group("/apiv1")`;
  - errors and flash messages are no longer lost when the form has a long text (the cookie has room for about 2 KB). The
    longest texts are left out of the old input instead, and `.hasold` is then false, so a page that edits something
    shows its saved values;
  - a hook shared by controllers (a mixin) may only name actions that each of them has;
  - `JWTMiddleware` sends a browser without a login to the route named `login`, and answers 401 when there is none or
    for a fetch call. It sent everyone back to the page they came from before;
  - code that shows the 400 text for a wrong number in a form: see `validation-and-forms`;
  - `CsrfCookieMiddleware` is no longer needed for `Path=/`, only for a cookie that lasts longer than an hour.
- v0.1.31: small fixes. `/assets/` doesn't list its folders, `MaxBody` over 10 MB is also for forms without files, and
  factories in the container that `Resolve` each other panic with the chain, where the app hung. To check in the app:
  - a body over the limit is 413 from an action too, where it was 400. When something before the action had read the form
    (`RateLimit` by a form value), the action ran with an empty one;
  - `.` and `..` as a value in `route.URL`, `route.MustURL`, `RedirectRoute` and `{{route …}}` are errors, and so is a
    slash in front of the value of `/{path...}`. Handle the error of `route.URL` where the value is from the user.
- v0.1.32: a faster router, and nothing most apps have to change. `Addmiddleware` and `AddmiddlewareGroup` still work, but
  `Middleware` does the same for both: `Middleware(one, two)`, `Middleware(middleware.WebMiddlewareGroup()...)`. JSON
  that is a list or a map can be read with `RequestBody[[]T]` and `RequestBody[map[string]T]`, which gave a 500.
  `AddRoutes` in the ORM lost random links when one of the routes lacked a value. Its links are now made as with
  `route.URL`, so values are escaped, `{$}` and `{path...}` work, and an empty value gives no link but a line in the log.
- v0.1.33: `art route:list [text]` shows the routes with their middleware (see `routes-and-urls`). Nothing to change in the
  app; list it under "Commands" in `AGENTS.md`.
- v0.1.35: search for a part of a text in an encrypted column with `SearchIndex` and `SearchEncrypted` (see
  `database-and-models`). Nothing to change in the app, except that an own `IDrivers` needs `CloneQuery_`.
- v0.1.36: `SearchEncrypted` looks for each word on its own, in any order, so `bear book` finds "The bears' book". Before,
  the search had to be in the text in one piece. An app that splits the search into words itself can stop doing it; one
  that needs the words next to each other checks that in the rows it gets. The blocks are the same: nothing to migrate.

## 5. Verify

```sh
art check
```

Then open the main pages in a running instance (`testing-going-apps`). Report the version from and to, what
changed in the app, and the verification results.
