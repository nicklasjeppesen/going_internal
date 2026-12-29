---
name: testing-going-apps
description: Writes and runs tests for a Going app — model tests, saving on a real test database with a fake publisher, listeners through the outbox, a smoke test that opens every route, the route-name check, architecture rules read from the code — and checks a change in a separate instance. Use when adding or changing tests, or before saying a change works.
---

# Testing Going apps

## What must be green

```sh
art check
```

It checks the format, runs `go vet` and every test, shows only what is wrong, and ends with an error when something is.
With an `art` older than v0.1.28: `gofmt -l . && go vet ./... && go test ./...`. Then open the changed pages in a running
instance before saying a change works. Fix the code, not the test, unless the rule itself changes.

## Layout and the test database

- Tests live in `internal/tests/`, mirroring `internal/app/` (`internal/tests/routes`, `internal/tests/models/post`,
  …). A test package is `<pkg>_test` and imports the package it tests, so it only uses exported names: export what a
  test needs rather than testing beside the code.
- The tests' helper package is `internal/tests/testdb`: `Open(t)` is a temp SQLite file with **all the app's
  migrations**, run by Going's own `Migrate` (running the files yourself would run `-- +down` too), with Going's ORM
  pointed at it (`DB_CONNECTION`, `DB_PATH`) and the routes registered; add a few users or other rows as the app
  grows. `internal/tests/models/user` shows a model test on it. Same schema as the app: no triggers or test-only
  columns. Insert rows as the app would (helpers like `testdb.Post(conn, teamID, testdb.Row{…})`).
- Code that goes through Going's ORM needs the ORM pointed at that database; code that builds URLs needs the routes
  registered once (`testdb.Routes()`; a route name registered twice panics).
- Rows with `Encrypted` columns need a key: set `DB_ENCRYPTION_KEYS` in the test with `t.Setenv`, made of 32 random
  bytes in base64. Never a real key.
- Don't hard-code ids the app chooses; use what the helper returns. Where two ids could be mixed up (a thing and its
  container), make them differ on purpose, so code that confuses them fails.

## Kinds of tests

- **Model behaviour** without a database where you can; **saving** on the test database with a fake publisher
  (save, check what was published, roll back); **listeners** through Going's outbox relay on a real database.
- **Rules and queries** get their own tests (who sees what, ordering, pagination).
- **A smoke test that opens every page**: `internal/tests/http/pages` gets every GET route on the app's router, logged in
  and without a login, and expects 200, a title and no error in the log. It catches a template missing a key, a panic
  and a read that fails (which gives an empty list, not an error page). A new page is covered by itself. You add:
  - to `seed`: what the pages show, so lists have rows;
  - to `addresses`: where to open a route with a `{field}` (`"/posts/{id}": "/posts/1"`);
  - to `otherAnswers`: a page that rightly answers something else than 200, with the reason. Never to hide a fault.
- **Access tests**: open every page as a user without access (another tenant, a non-member) and fail if the
  private data shows or the answer isn't 404.
- **Route names**: `internal/tests/routes/route_names_test.go` runs `route.VerifyGoFiles` and
  `route.VerifyTemplates`.
- **Architecture rules read from the code** (`go/ast`, `internal/tests/architecture`): the template checks that
  controllers have only CRUD actions and that there is no service layer. Once the app has conventions worth keeping (controllers
  only with CRUD actions, no types in functions, imports one way, no SQL outside infrastructure, no hand-built
  URLs, before-actions registered for the actions that use them), a test that reads the code keeps them. A rule
  that only lives in a text gets forgotten. When a rule changes, change the test, `AGENTS.md` and the
  app's own skill together.
- Test your app, not Going: don't test routing, validation tags or the scheduler themselves.

## A separate instance

Check a change without touching your real database, with its own port and data folder:

```sh
T=/tmp/app-test; mkdir -p $T
DB_PATH="file:$T/test.db" art migrate
APP_PORT=8445 DB_PATH="file:$T/test.db?_journal_mode=WAL&_busy_timeout=5000" go run .
curl -sk -o /dev/null -w "%{http_code}\n" https://localhost:8445/<page>
```

- Start it from the repo root (views, assets and migrations are read relative to it). Templates and Go code load at
  start-up: restart after changing them. CSS/JS under `/assets/` are read from disk on every request.
- A self-signed cert isn't trusted by every browser: check pages with `curl -k`.
- POST forms need the CSRF cookie and token: GET a page with a cookie jar, read the token from the page, then POST
  with `csrf_token` and the referer. A redirect is 302/303; validation errors come back as a 303 to the referer.
- Read a real database only through a copy (`sqlite3 app.db ".backup /tmp/copy.db"`).
- `zsh` fails on unmatched globs (`rm -f x.db*`): name the files.
