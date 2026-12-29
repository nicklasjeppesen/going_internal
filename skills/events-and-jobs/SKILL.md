---
name: events-and-jobs
description: Adds domain events with Going's dispatcher and transactional outbox, listeners for side effects, an activity log with field changes, background jobs at an interval or at fixed times (every night at 3), and websocket hubs in a Going app. Use when something should happen after a change (a mail, a push, a log line, a follow-up), when adding a periodic or nightly job, or when adding real-time updates.
---

# Events, jobs and hubs

Going's docs: `.agents/skills/writing-going-apps/scripts/going-docs.sh events` (and `events/outbox`, `jobs`,
`logging`, `socket`, `channels`).

## Domain events

- A domain event is a plain, comparable struct (no slices) describing something that already happened, with
  `EventName()` (`"post.published"`), one package per area under `internal/app/events/<area>`. **Never rename an
  `EventName`.**
- A model records its events while it changes (every ORM row is an `events.Recorder`: `Record(…)`,
  `ReleaseEvents()`) and publishes them in its save: `publisher.PublishAll(ctx, post.ReleaseEvents()...)` inside the
  save's `db.Transaction`. The publisher (`events.Publisher`) is a parameter, from the controller's `Loader`; in a
  test a fake one collects the events.
- A listener is a function taking its event (`func SendPublishedMail(ctx context.Context, e postevents.Published)
  error`), registered on the dispatcher with `events.ListenTo` / `events.On` in one `RegisterEvents(d)`. Sync
  listeners do what belongs with the change (a log line, a follow-up row); async ones (`events.Async()`) do what
  leaves the process (mail, push). A listener needing something from outside can be a factory asking for interfaces,
  resolved from the container (`events.WithResolver(container)`).
- Side effects belong in listeners, not in controllers or the model's save.

## The outbox

- Wire Going's outbox (`events/outbox`) in the container: register an `*events.Dispatcher` (with your listeners),
  an `*outbox.Relay` built from it (`outbox.NewRelay(d, outbox.WithActor(current.UserID, asUser))`), and bind
  `events.Publisher` to the relay. Add its tables (`outbox.Schema(driver)`) as a migration, and register
  `relay.Job()` with the other jobs so failed deliveries are retried.
- `PublishAll` inside the save's transaction stores the events with the change and delivers them after commit:
  never lost once the change is stored, never stored for a change that rolled back.
- There is one delivery per **named** listener (the function's name): renaming a listener gives up its pending
  deliveries after a deploy — pin the name with `events.Name`. Unnamed listeners (inline funcs) never run through
  the outbox.
- A sync delivery commits with what the listener writes, so it runs once; what leaves the process is delivered at
  least once, so make it safe to repeat.
- With `WithActor`, listeners run as the user who caused the event.
- Test listeners through the relay on a real database (wait for the relay, then shut the dispatcher down).

## An activity log (when the app needs history)

- Store an event row per thing that happened, with typed references, not text: an `action` constant (stored, so
  **never rename one**), the thing, a target (a field change, a person) and the creator. Make the sentence when it is
  shown, with names as they are now.
- A changed field is an immutable "field change" row (field, label, kind, value before and after).
- Long texts get versions: a new version is a new immutable row and the thing points at it; restoring moves the
  pointer.
- Store only the path of a line's link, relative to where the thing lives, and build the whole address when shown,
  so links follow a thing that moves. Keep a test that every action constant has a text.

## Jobs

- A job returns `jobs.Job{Title, Interval or At, Runner, TerminateAfter}` (`art make:job <Name>`) and is registered in
  `RegisterJobs` in `internal/app/jobs/base.go`. Use `job.Ctx()` for cancellation and give HTTP clients a timeout.
- **Every so often: `Interval: 5 * time.Minute`. At a fixed time (from v0.1.23): `At`.** Never check the clock in a job
  that runs every minute, and don't add a cron library:

  ```go
  At: jobs.Daily("03:00").In(copenhagen),       // or jobs.Weekly(time.Monday, "07:30")
  At: jobs.Monthly(1, "06:00").In(copenhagen),  // 31 is always the last day of the month
  ```

  Without `In` it is the server's local time, which is often UTC. `copenhagen` comes from
  `time.LoadLocation("Europe/Copenhagen")`: check its error. A time that isn't written `"HH:MM"` panics at start-up.
- `CreateJob` returns an error, and the job never runs, with both or neither of `Interval` and `At`, or without a
  `Runner`: check it in `RegisterJobs` (`log.Fatal(err)`).
- **A job never runs at start-up**: only after its first interval, or at its next time. Run it once yourself if its data
  is needed right away.
- **A time that passes while the app is down is skipped**, and every instance of the app runs the job. Let it handle
  everything that is due, not "yesterday", and make it safe to run twice.
- A panic in a job is logged and the job runs again next time (from v0.1.23). One in a goroutine the job starts still
  stops the app. A run that is due while the previous one is still running is skipped.
- A job resolves what it needs (interfaces) from the container. It has no user in ctx.
- Data from outside (feeds, weather, prices) is fetched by a job and stored; pages never wait on an outside service.
- An env flag (e.g. `JOBS_ENABLED=false`) to turn off outside fetching keeps development and tests quiet.

## Websocket hubs

- `art make:hub <Name>` in `internal/app/http/hubs`, registered in `internal/routes/socket.go` with
  `socketRouter.MapHub("/ws/x", &hubs.X{})`.
- A controller or listener sends to a hub through `channels.WebSocketMessageProvider`
  (`SendMessageToSocket(channels.Socket{URL: "/ws/x", Message: …})`).
- Put hubs that carry personal data behind the same auth as the pages.
- Return the error from a handler: Going logs it as `websocket handler failed` (from v0.1.24), so don't log it too, and
  keep secret values out of its text. The browser isn't told: send it a message if the page should show it.
- The connection stays open after an error or a panic in a handler. Unlock with `defer`, or a panic leaves the lock
  taken.

## Logging (from v0.1.23)

- Log with the standard `log/slog`: a fixed message, and what varies as attributes:
  `slog.Error("could not send the mail", "user", user.Id, "error", err)`. No logging library.
- `Error` is something that failed and someone should look at, `Warn` something odd the app handled, `Info` something
  normal worth knowing, `Debug` details for finding a fault.
- **Never log secrets or personal data**: passwords, tokens, keys, a whole request, form or model. Log the id.
- Don't log an error you return: the one who handles it logs it, once. Going already logs failed queries, panics in
  requests, jobs and hubs, and errors from hubs.
- `LOG_FORMAT` (`json`, `text` or empty for plain lines), `LOG_LEVEL` (`debug`, `info`, `warn`, `error`) and
  `DB_SLOW_QUERY_MS` (500 when empty, 0 is off) are set in `.env`, see `running-in-production`. `LOG_LEVEL=debug` shows
  every query a page runs, without its values: use it to find an N+1.
- In a goroutine you start yourself, recover and call `logging.Panic("import panicked", recovered, debug.Stack())`
  (`super/logging`): Going can't catch a panic there, and it stops the app.
