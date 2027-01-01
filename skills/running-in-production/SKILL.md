---
name: running-in-production
description: Runs a Going app in a container or behind a reverse proxy — TLS, ports, cgo for SQLite, files read from disk, the data folder, health checks, secrets from the environment, log settings and slow queries, and deploying. Use when writing a Dockerfile, deploying, changing how the app starts or what it logs.
---

# Running in production

Going's docs: `.agents/skills/writing-going-apps/scripts/going-docs.sh app`.

- **TLS**: `app.NewApp()` always sets `UseTLS = true` (checked against v0.1.26), and locally the app runs HTTPS with
  `cert.pem`/`key.pem` in the repo root (`art make:cert localhost`, or `mkcert` for a trusted one). Behind a reverse
  proxy that terminates HTTPS (Docker hosts, PaaS), set it from the environment after `NewApp()`:
  `app.UseTLS = os.Getenv("APP_TLS") != "false"`, and map the platform's `PORT` to `APP_PORT`.
- **`.env` must exist** (Going stops without it; an empty one is fine in a container when the environment has the values;
  without an `APP_KEY` the app stops too). Read secrets (`APP_KEY`, API
  keys, mail passwords) from the environment; never bake them into the image or commit them. Make `APP_KEY` with
  `openssl rand -hex 32`, and keep it: it signs and encrypts.
- **`DB_ENCRYPTION_KEYS`**, when a row has `Encrypted` columns (`openssl rand -base64 32`): keep a copy, but not with the
  database's backups. Losing it loses the data. To replace a key, put the new one first (`<new>,<old>`), `Update()`
  every encrypted row (`.WithDeleted()` too, when the row has soft delete), and only then remove the old one. The job
  that packs a `SearchIndex` encrypts its blocks again by itself.
- **Logs** (from v0.1.23) go to standard error. Set `LOG_FORMAT=json` when a log service reads them, and leave it empty
  locally. `LOG_LEVEL` is `debug`, `info` (when empty), `warn` or `error`; `debug` logs every query, so don't leave it on.
  A query over `DB_SLOW_QUERY_MS` (500 when empty, 0 is off) is logged as `slow query`, without its values; raw SQL isn't
  timed. Put comments in `.env` on their own line: `LOG_FORMAT= # json` is not a format.
- **Jobs run in every instance** of the app. With several, let one of them register the jobs. Jobs with `At` use the
  server's time zone (often UTC) unless they say `.In(location)`, and a time that passes during a deploy is skipped.
- **SQLite needs cgo** (`mattn/go-sqlite3`): build with `CGO_ENABLED=1` on an image with `gcc musl-dev`
  (`golang:<version>-alpine`).
- **Files are read from disk relative to the working directory**: copy `internal/resources` and
  `internal/database/migrations` next to the binary, and start it from that folder.
- Install `tzdata` in the final image if the app uses `time.LoadLocation`, which it needs to show times from PostgreSQL
  in local time (they are read in UTC) and to run a job at a local time.
- Keep the database and uploads in a mounted data folder (e.g. `DATA_DIR=/data`, `DB_PATH`, `UPLOAD_DIR`), with
  SQLite in WAL mode and a busy timeout (`?_journal_mode=WAL&_busy_timeout=5000`).
  The `-wal` file beside the database belongs to it: never delete it, and copy both. Going empties it at 16 MB, but not
  while somebody reads for a long time.
- **PostgreSQL** is `DB_CONNECTION=Postgres` (capital P) with `DB_HOST`, `DB_PORT` (5432 when empty), `DB_USER`, `DB_PASS`
  and `DB_DATABASE`. Without `DB_SSLMODE` Going connects without TLS, which is only for a private network.
  Over any other set `DB_SSLMODE=verify-full`, and `DB_SSLROOTCERT` to the provider's certificate file when it isn't signed
  by a public authority. `require` encrypts, but doesn't check who answers.
  A query, `BEGIN` or `COMMIT` that PostgreSQL doesn't answer within 30 seconds fails (`DB_ANSWER_TIMEOUT_MS`, 0 is no
  limit). For a report that takes longer, give its ctx a limit of its own with `context.WithTimeout`: then that one
  counts. Migrations have no limit.
  An app has at most 20 connections, and further queries wait for their turn. PostgreSQL takes 100 in all, so there is
  room for four instances; with more of them, or a bigger database, set it in `main.go`:
  `db.Pool().SetMaxOpenConns(10)` and `SetMaxIdleConns(10)`.
- Add a `/health` route that answers without login.
- **Run `art migrate` in the deploy**, before the new version starts: the template doesn't run migrations at start-up.
  It exits with an error code when one fails; stop the deploy there. Test a new one on a copy of the production
  database first. Prefer a new migration to `art migrate:rollback` in production, since a rollback deletes data.
- Never deploy a local `replace` of going_internal.
- After a deploy, check the health route and a page or two, and the logs for errors, panics and slow queries.
