---
name: websockets
description: Builds real-time features in a Going app from hub to page — a socket.Hub with its login check, rooms and sending to a user, sending from a controller or job, the browser side with socket.js (GOSocket), connecting again without losing anything, who is online, "is writing …", and tests over a real websocket, with a complete worked example. Use when a page must update by itself, for chat, notifications, presence or live lists, or when changing a hub, routes/socket.go or socket.js.
---

# Websockets

Going's docs: `.agents/skills/writing-going-apps/scripts/going-docs.sh socket` (and `channels`).

**The whole example is in [references/live-wall.md](references/live-wall.md)**: a page where messages, who is online and
who is writing show up live, with migration, model, login check, hub, controller, view, script and test. Copy from it,
and rename. What is below is why it looks as it does. Checked against Going v0.1.33.

## How it fits together

```
form ──POST──▶ controller ──▶ model saves ──▶ SendMessageToSocket ──▶ hub.AppReceiver ──▶ room / user
                                                                                            │
page ◀── socket.on("message", …) ◀── socket.js (GOSocket) ◀──────── websocket ◀─────────────┘
page ──── socket.invoke("typing") ──────────────────────────────────▶ hub.On("typing", …)
```

- **Write over HTTP, and use the socket to tell.** The form is an ordinary POST with CSRF, validation and a model, and
  works without JS. The socket carries only what may be lost: "there is something new", "is writing …".
- **The server tells the others, not the sender's browser.** When the browser has to say "I posted 17", the others
  hear nothing if its tab closes first. If a browser does name a thing, send only its id, load it in the hub, and check
  that it is the user's.
- A message both ways is `{"type": "typing", "payload": [...]}`. Write the events of a hub, in both directions, in the
  comment on its struct: nothing else ties the Go and the JS together.

## The hub

- `art make:hub <Name>` makes it in `internal/app/http/hubs`; register it in `internal/routes/socket.go`. There is **one
  instance of a hub for everyone**, and each connection runs its handlers in its own goroutine: guard your own fields
  with a mutex, or keep what belongs to a connection on the client (`SetProperty`, `RoomID`).
- `RegisterRoutes` maps events to handlers, `func(parameters []string, client *socket.Client) error`. **The parameters
  are always texts, and the browser chooses them**: check how many there are, and parse them.
- Dependencies come in `Loader(...)`, as in a controller. It returns nothing.
- There is no "connected" callback: the page sends a first event (`join`), and handlers ignore a client that hasn't.
- **Use `context.WithoutCancel(client.Auth.R.Context())` for the database.** The request the connection came from is
  over, so its context is cancelled and every query fails with `context canceled`. The logged-in user is still in it.
- `CancelConnection(client)` runs when a connection closes, **before** the client is taken out of its rooms. Call
  `hub.Rooms.RemoveClientFromRooms(client)` first when you then tell the others who is left.
- Return an error to have it logged; don't log it too. The connection stays open, and the browser isn't told.
- `client.SendMessage("message", a, b)` calls the browser's callback as `callback(a, b)`. Send a small struct with what
  the page shows, never a whole row. A list is one argument.

## Who gets it

| To | How |
| --- | --- |
| this connection | `client.SendMessage(event, …)` |
| everyone in a room | `hub.Rooms.Getroom(id).SendMessage(event, …)` (`nil` when there is no such room) |
| a user, in all their tabs | `hub.AddClient(client)` in `join`, then `hub.SendToUser(userID, event, …)`, where the id is a text. It is false when they are offline: send a mail or a push instead |
| from a controller, listener or job | `channels.WebSocketMessageProvider{}`'s `SendMessageToSocket(channels.Socket{URL, Message, Data})`, which ends in the hub's `AppReceiver` |

- **A room per thing** (a post, a chat): check access in `join`, through the model, and use the thing's id as the room's:

  ```go
  post, err := postmodel.FindFor(clientContext(client), id) // only one the user may see
  if err != nil {
  	return nil
  }
  room := hub.Rooms.CreateRoomWithCustomUUID("post", strconv.FormatInt(post.Id, 10)) // finds it, or makes it
  return hub.Rooms.AddClientToRoom(client, room.ID)
  ```

  Someone who loses access stays in the room until the connection closes, and so does someone who logs out. For
  private data, check again when sending, or send only the id and let the page fetch it.
- `client.GetManager().Broadcast(…)` reaches **every connection on every hub**. Use a room.
- Send after the change is committed, never inside `db.Transaction`. In an app with the outbox, send from a listener.
- `AppReceiver` runs one message at a time for all hubs: no slow work there. A `URL` without a hub is dropped in
  silence, so keep the address in a constant beside the hub.
- Rooms and connections are in this process's memory: with more than one instance of the app, a message only reaches
  those connected to the same one.

## Login

- **Websocket routes are not behind the web middleware group.** Give `MapHub` the login check as middleware, and the
  connection is refused with 401 before the hub sees it:
  `socketRouter.MapHub(hubs.MessageHubURL, new(hubs.MessageHub), middleware.SocketAuthMiddleware)`.
- `SocketAuthMiddleware` (in the example) reads the template's session cookie and puts the user in the context for
  `current.User`, **and** the id under `constants.Auth_id`, where Going looks. Without the last one, `AddClient` puts
  everyone under the same empty id, and `SendToUser` finds nobody.
- `middleware.JWTMiddleware`, which older Going apps use here, doesn't work with the template's login.
- Never put `LoggingMiddleware` on a socket route: it wraps the response, and the connection can't be upgraded.
- Take the user from the connection, never from a parameter.
- Going refuses a connection from another site's page: `Origin` must be the request's host or `APP_URL`. Behind a proxy,
  keep the `Host` header.

## The browser: socket.js

`base.tmpl` loads `socket.js`, an ordinary script that makes `GOSocket` global, so a page's module just uses it.

| `GOSocket` | |
| --- | --- |
| `new GOSocket(url, options)` | the address is `` `wss://${location.host}/ws/…` `` (the app always runs HTTPS) |
| `on(event, callback)` | one callback per event: a second one replaces the first |
| `onOpen`, `onClose`, `onError` | one callback each |
| `start()` | connects. Call it **after** the handlers are set |
| `invoke(event, …values)` | sends; every value becomes a text |
| `isConnected()`, `off(event)` | |
| `close()` | closes for good, without connecting again |

- **It connects again by itself**, after 2, 4, 8 … and at most 60 seconds (`reconnectDelay`, `maxReconnectDelay`), and
  **gives up after 10 attempts**, about 6 minutes. A page that stays open needs `maxReconnectAttempts: Infinity`.
- **The server has forgotten a connection that comes back**: rooms and `AddClient` are gone. So `join` in `onOpen`, which
  runs every time, never once after `start()`.
- **Events sent while it was down are lost.** Let `join` carry the id of the last message on the page, answer with what is
  newer, and skip the ids the page already has. This also covers the moment between the page and the connection.
- **What is queued while it is down is sent before `onOpen`**, so before `join`. Set `enableQueueing: false` when a
  handler needs `join` first. Nothing that matters goes over the socket anyway.
- Put text in with `textContent`, in a copy of a `<template>` from the view, so the markup stays in one place.
- Send "is writing" at most every few seconds, and let it disappear by itself: the event that ends it can be lost.
- Show when the connection is gone, in an element with `role="status"`.
- The page's code goes in `assets/js/pages/<area>.js` (see `templates-and-frontend`). Don't change `socket.js` for one page.

## Checking it

- Test a hub over a real websocket (`internal/tests/http/hubs` in the example): without a login, what each event gives,
  and that the others are told when someone leaves. Send an `Origin`, or the connection is refused.
- **Call `hub.AppReceiver(…)` in a test, not `SendMessageToSocket`.** There is one channel for the whole process, and
  `testdb.Open` has already registered the app's routes, which read from it.
- Run them with `go test -race ./internal/tests/http/hubs`.
- Then look at the page with two users in two browsers: send, write, stop the app and start it again, and see that what
  was sent meanwhile comes.
- Nothing arrives? Look at the connection in the browser's network tab: 401 is the login, 403 the `Origin`. Then the log:
  `websocket handler failed` with `this event type is not supported` is a name that differs between Go and JS.
