# Example: a live wall of messages

`/messages` shows the latest messages, who has the page open and who is writing. Everyone logged in sees the same wall;
`SKILL.md` shows what changes with a room per thing. The code is written for Going's template and was run and
tested as it is here, on Going v0.1.33. Write your app's module (the first line of `go.mod`) for `yourapp` in the
imports, and run `art migrate` after adding the migration.

1. [Table, row, form and model](#1-table-row-form-and-model)
2. [The login check](#2-the-login-check)
3. [The hub](#3-the-hub)
4. [Controller and routes](#4-controller-and-routes)
5. [The page](#5-the-page)
6. [The test](#6-the-test)

## 1. Table, row, form and model

`internal/database/migrations/scripts/20270101120000_messages.sql`

Use a new timestamp: `art make:migration messages`.

```sql
-- The messages on the wall (/messages), newest last.
-- +up
CREATE TABLE messages (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    content TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
-- +down
DROP TABLE messages;
```

`internal/app/models/db/message.go`

```go
package db

import (
	"context"

	. "github.com/nicklasjeppesen/going_internal/super/db"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

// Message is a row in messages.
type Message struct {
	ActiveRecord[*Message] `json:"-" swaggerignore:"true"`
	User_id                int64  `json:"user_id"`
	Content                string `json:"content"`
}

func (_message Message) DB(ctx context.Context) *Message {
	message := &_message
	message.Table = "messages"
	message.Columns = message.columns()
	message.ParentDB = CreateORM(ctx, message)
	return message
}

func (message *Message) columns() Columns {
	return Columns{
		"user_id": &message.User_id,
		"content": &message.Content,
	}
}

// User is who wrote it.
func (message *Message) User() BelongsTo[*User] {
	return message.BelongsTo(User{}.DB(message.GetCtx()))
}
```

`internal/app/forms/message_form.go`

```go
package forms

// MessageForm is what a user sends to put a message on the wall.
type MessageForm struct {
	Content string `form:"content" json:"content" validate:"required,max=1000"`
}
```

`internal/app/models/message/message.go`

```go
// Package messagemodel is the messages on the wall. Post writes one; Recent
// and After read them, oldest first.
package messagemodel

import (
	"context"
	"slices"
	"strings"

	"yourapp/internal/app/current"
	"yourapp/internal/app/forms"
	"yourapp/internal/app/models/db"
)

// Message is a message on the wall.
type Message struct {
	*db.Message
}

// Payload is a message as the browser gets it over the websocket: only what
// the page shows.
type Payload struct {
	Id      int64  `json:"id"`
	Author  string `json:"author"`
	Content string `json:"content"`
}

// Post writes a message from the logged-in user. It is read again, because a
// row that was just saved hasn't loaded its relations.
func Post(ctx context.Context, form forms.MessageForm) (*Message, error) {
	row, err := db.Message{User_id: current.UserID(ctx), Content: strings.TrimSpace(form.Content)}.DB(ctx).Save()
	if err != nil {
		return nil, err
	}
	return &Message{Message: db.Message{}.DB(ctx).With("User").Where("id", row.Id).First()}, nil
}

// Recent is the latest limit messages.
func Recent(ctx context.Context, limit int) []*Message {
	list := wrap(db.Message{}.DB(ctx).With("User").OrderByDesc("id").Limit(limit).Get())
	slices.Reverse(list)
	return list
}

// After is the messages newer than id, at most limit.
func After(ctx context.Context, id int64, limit int) []*Message {
	return wrap(db.Message{}.DB(ctx).With("User").Where("id", ">", id).OrderBy("id").Limit(limit).Get())
}

// Author is the name of who wrote it.
func (message *Message) Author() string { return message.User().Item().Name }

// Payload is the message for the websocket.
func (message *Message) Payload() Payload {
	return Payload{Id: message.Id, Author: message.Author(), Content: message.Content}
}

func wrap(rows []*db.Message) []*Message {
	list := make([]*Message, 0, len(rows))
	for _, row := range rows {
		list = append(list, &Message{Message: row})
	}
	return list
}
```

## 2. The login check

Shared by every hub that needs a login.

`internal/app/http/middleware/socket.go`

```go
package middleware

import (
	"context"
	"net/http"
	"strconv"

	"yourapp/internal/app/current"
	usermodel "yourapp/internal/app/models/user"

	"github.com/nicklasjeppesen/going_internal/super/constants"
	"github.com/nicklasjeppesen/going_internal/super/request"
)

// SocketAuthMiddleware is the login check of a websocket route, which is not
// behind WebMiddlewareGroup. The user is in the context as on a page
// (current.User), and the id is where Going's hubs look for it
// (client.Auth, hub.AddClient). Without a login the connection is refused.
func SocketAuthMiddleware(next request.Handler) request.Handler {
	return func(req *request.Requestbase) {
		ctx := req.R.Context()
		if cookie, err := req.R.Cookie(SessionCookie); err == nil {
			if user, err := usermodel.FromSession(ctx, cookie.Value); err == nil {
				ctx = current.With(ctx, user.User)
				ctx = context.WithValue(ctx, constants.Auth_id, strconv.FormatInt(user.Id, 10))
				next(req.Withcontext(ctx))
				return
			}
		}
		http.Error(req.W, "log in first", http.StatusUnauthorized)
	}
}
```

## 3. The hub

`internal/app/http/hubs/message_hub.go`

```go
package hubs

import (
	"context"
	"slices"
	"strconv"

	"yourapp/internal/app/current"
	messagemodel "yourapp/internal/app/models/message"

	"github.com/nicklasjeppesen/going_internal/super/channels"
	socket "github.com/nicklasjeppesen/going_internal/super/socket"
)

// MessageHubURL is the hub's address, in routes/socket.go and for what sends
// to it.
const MessageHubURL = "/ws/messages"

// wallRoom is the room everyone on the page is in.
const wallRoom = "wall"

// missedLimit is how many messages a page that connects again can catch up on.
const missedLimit = 200

// MessageHub keeps the wall (/messages) up to date.
//
// From the browser: join(lastId), typing().
// To the browser:   message(payload), online(names), typing(name).
type MessageHub struct {
	socket.BaseHub
}

// RegisterRoutes maps the events a browser can send to their handlers.
func (hub *MessageHub) RegisterRoutes() {
	hub.Rooms.CreateRoomWithCustomUUID(wallRoom, wallRoom)
	hub.On("join", hub.join)
	hub.On("typing", hub.typing)
}

// join puts the connection in the room and sends what it has missed since
// lastId, so nothing is lost between the page and the connection, or while the
// connection was down.
func (hub *MessageHub) join(parameters []string, client *socket.Client) error {
	if len(parameters) != 1 || client.RoomID != "" {
		return nil
	}
	lastID, err := strconv.ParseInt(parameters[0], 10, 64)
	if err != nil {
		return nil
	}
	if err := hub.Rooms.AddClientToRoom(client, wallRoom); err != nil {
		return err
	}
	client.RoomID = wallRoom
	for _, message := range messagemodel.After(clientContext(client), lastID, missedLimit) {
		if err := client.SendMessage("message", message.Payload()); err != nil {
			return err
		}
	}
	hub.sendOnline()
	return nil
}

// typing tells the others that the user is writing. The name is the one behind
// the connection, never one the browser sends.
func (hub *MessageHub) typing(_ []string, client *socket.Client) error {
	if client.RoomID != wallRoom {
		return nil
	}
	user := current.User(clientContext(client))
	for _, other := range hub.Rooms.Getroom(wallRoom).GetClients() {
		if current.UserID(clientContext(other)) != user.Id {
			other.SendMessage("typing", user.Name)
		}
	}
	return nil
}

// AppReceiver gets what the app sends with SendMessageToSocket.
func (hub *MessageHub) AppReceiver(message channels.Socket) {
	if message.Message == "message" {
		hub.Rooms.Getroom(wallRoom).SendMessage("message", message.Data["payload"])
	}
}

// CancelConnection runs when a connection closes, while it is still in its
// rooms: take it out first, so it isn't counted as online.
func (hub *MessageHub) CancelConnection(client *socket.Client) {
	if client.RoomID == "" {
		return
	}
	hub.Rooms.RemoveClientFromRooms(client)
	hub.sendOnline()
}

// sendOnline sends everyone the names of who is there, each person once however
// many tabs they have.
func (hub *MessageHub) sendOnline() {
	room := hub.Rooms.Getroom(wallRoom)
	names := map[int64]string{}
	for _, client := range room.GetClients() {
		user := current.User(clientContext(client))
		names[user.Id] = user.Name
	}
	list := make([]string, 0, len(names))
	for _, name := range names {
		list = append(list, name)
	}
	slices.Sort(list)
	room.SendMessage("online", list)
}

// clientContext is the connection's context, with the logged-in user. The
// request it came from is over, and its context cancelled, so the database
// would refuse it as it is.
func clientContext(client *socket.Client) context.Context {
	return context.WithoutCancel(client.Auth.R.Context())
}
```

`internal/routes/socket.go`

```go
socketRouter.MapHub(hubs.MessageHubURL, new(hubs.MessageHub), middleware.SocketAuthMiddleware)
```

## 4. Controller and routes

`websocketChannel` is in `controller_base.go`. A controller in another package (`auth`, `admin`) makes its own
`channels.WebSocketMessageProvider{}`.

`internal/app/http/controller/message_controller.go`

```go
package controller

import (
	"net/http"

	"yourapp/internal/app/forms"
	"yourapp/internal/app/http/hubs"
	messagemodel "yourapp/internal/app/models/message"

	"github.com/nicklasjeppesen/going_internal/super/channels"
)

// MessageController is the wall (/messages).
type MessageController struct {
	ControllerBase
}

// Index shows the latest messages.
func (c *MessageController) Index(r Request) Result {
	return View("messages.index", Params{"Title": "Beskeder", "Messages": messagemodel.Recent(r.R.Context(), 50)})
}

// Store writes a message and sends it to everyone who has the page open.
func (c *MessageController) Store(r RequestBody[forms.MessageForm]) Result {
	fetch := r.R.Header.Get("X-Requested-With") == "fetch"
	if result := r.Validate(); result.HasError {
		if fetch {
			return Response.PrintJson(map[string]any{"errors": result.Errors}, http.StatusUnprocessableEntity)
		}
		return Response.WithErrors(result.Errors).Back()
	}
	message, err := messagemodel.Post(r.R.Context(), r.Body)
	if err != nil {
		return ServerError(err)
	}
	websocketChannel.SendMessageToSocket(channels.Socket{
		URL: hubs.MessageHubURL, Message: "message", Data: map[string]any{"payload": message.Payload()},
	})
	if fetch {
		return Response.PrintJson(map[string]any{"id": message.Id}, http.StatusCreated)
	}
	return Response.RedirectRoute("messages.index")
}
```

`internal/routes/web.go`

```go
messages := new(MessageController)
webrouter.Get("/messages", messages, "Index").Name("messages.index")
webrouter.Post("/messages", messages, "Store").Name("messages.store")
```

## 5. The page

`internal/resources/views/messages/index.tmpl`

```html
{{ define "messages.index" }}
<div class="card" id="wall">
    <h1>{{ .Title }}</h1>
    <p>Online: <span id="wall-online">–</span></p>
    <ul id="wall-messages" aria-live="polite">
        {{ range .Messages }}
        <li data-id="{{ .Id }}"><strong>{{ .Author }}</strong> <span>{{ .Content }}</span></li>
        {{ end }}
    </ul>
    <template id="wall-message"><li><strong></strong> <span></span></li></template>
    <p id="wall-typing" hidden></p>
    <form id="wall-form" action="{{route "messages.store"}}" method="post">
        {{component "shared.input" "Title" "Besked" "Name" "content" "Type" "text" "Value" (old "content" .) "Errors" .errors}}
        {{csrf_token .}}
        <button type="submit">Send</button>
    </form>
    <p id="wall-status" role="status"></p>
</div>
{{ end }}

{{ define "messages.index_footer" }}
<script type="module" src="/assets/js/pages/messages.js"></script>
{{ end }}
```

`internal/resources/assets/js/pages/messages.js`

```js
// The wall (/messages): new messages, who is online and who is writing, from
// MessageHub. GOSocket is global, from socket.js in base.tmpl. Without JS the
// form still works; the page just isn't live.

const TYPING_EVERY = 3000; // send "typing" at most this often
const TYPING_SHOWN = 5000; // and show it this long

const wall = document.getElementById("wall");
if (wall) start();

function start() {
    const list = document.getElementById("wall-messages");
    const form = document.getElementById("wall-form");
    const status = document.getElementById("wall-status");
    const typing = document.getElementById("wall-typing");
    const field = form.elements.content;
    let typingTimer;
    let typingSent = 0;

    // Queueing is off: what was queued is sent before onOpen, so before "join".
    const socket = new GOSocket(`wss://${location.host}/ws/messages`, {
        enableQueueing: false,
        maxReconnectAttempts: Infinity,
    });

    // Runs on every connection, also after a lost one: join again, and get what
    // came since the last message on the page.
    socket.onOpen(() => {
        status.textContent = "";
        socket.invoke("join", list.lastElementChild?.dataset.id ?? 0);
    });
    socket.onClose(() => { status.textContent = "Forbindelsen er væk. Prøver igen …"; });

    socket.on("message", (message) => {
        if (list.querySelector(`[data-id="${Number(message.id)}"]`)) return; // already here
        const item = document.getElementById("wall-message").content.firstElementChild.cloneNode(true);
        item.dataset.id = message.id;
        item.querySelector("strong").textContent = message.author;
        item.querySelector("span").textContent = message.content;
        list.append(item);
        typing.hidden = true;
    });
    socket.on("online", (names) => {
        document.getElementById("wall-online").textContent = names.join(", ");
    });
    socket.on("typing", (name) => {
        typing.textContent = `${name} skriver …`;
        typing.hidden = false;
        clearTimeout(typingTimer);
        typingTimer = setTimeout(() => { typing.hidden = true; }, TYPING_SHOWN);
    });
    socket.start(); // after the handlers, so no event comes before them

    field.addEventListener("input", () => {
        if (Date.now() - typingSent < TYPING_EVERY) return;
        typingSent = Date.now();
        socket.invoke("typing");
    });

    form.addEventListener("submit", async (event) => {
        event.preventDefault();
        try {
            const answer = await fetch(form.action, {
                method: "POST",
                headers: { "X-Requested-With": "fetch" },
                body: new URLSearchParams(new FormData(form)),
            });
            if (!answer.ok) {
                const { errors } = await answer.json().catch(() => ({}));
                status.textContent = Object.values(errors ?? {}).flat().join(" ") || "Beskeden blev ikke sendt.";
                return;
            }
        } catch {
            status.textContent = "Beskeden blev ikke sendt.";
            return;
        }
        // The message itself comes back through the socket, as for everyone else.
        status.textContent = "";
        field.value = "";
        typingSent = 0;
    });
}
```

## 6. The test

It imports `github.com/gorilla/websocket`, which Going already brings: run `go mod tidy` afterwards, so `go.mod` lists
it as a direct dependency. The smoke test in `internal/tests/http/pages` opens the page by itself.

`internal/tests/http/hubs/message_hub_test.go`

```go
// Package hubs_test talks to the hubs over real websockets.
package hubs_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"yourapp/internal/app/current"
	"yourapp/internal/app/forms"
	"yourapp/internal/app/http/hubs"
	"yourapp/internal/app/http/middleware"
	messagemodel "yourapp/internal/app/models/message"
	usermodel "yourapp/internal/app/models/user"
	"yourapp/internal/tests/testdb"

	"github.com/gorilla/websocket"
	"github.com/nicklasjeppesen/going_internal/super/channels"
	"github.com/nicklasjeppesen/going_internal/super/socket"
)

// serve is a server with only the hub, behind its login check. It uses
// Webrouter.RegisterRoutes, because Router.RegisterRoutes also starts reading
// the app's one channel, which testdb.Open's routes already read: what
// SendMessageToSocket sends would reach either of them. Call AppReceiver.
func serve(t *testing.T) (*hubs.MessageHub, string) {
	t.Helper()
	testdb.Open(t)
	hub, router, mux := new(hubs.MessageHub), socket.NewSocketRouter(), http.NewServeMux()
	router.MapHub(hubs.MessageHubURL, hub, middleware.SocketAuthMiddleware)
	router.Webrouter.RegisterRoutes(mux)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return hub, server.URL
}

// login makes a user and gives the context and the session token.
func login(t *testing.T, name string) (context.Context, string) {
	t.Helper()
	ctx := context.Background()
	user, err := usermodel.Register(ctx, forms.RegistrationForm{Name: name, Email: name + "@example.com", Password: "Hemmelig1"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := user.StartSession(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	return current.With(ctx, user.User), token
}

// connect opens a websocket as a browser does: with an Origin, and the cookie.
func connect(t *testing.T, url, token string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	header := http.Header{"Origin": {url}}
	if token != "" {
		header.Set("Cookie", middleware.SessionCookie+"="+token)
	}
	conn, answer, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(url, "http")+hubs.MessageHubURL, header)
	if err == nil {
		t.Cleanup(func() { conn.Close() })
	}
	return conn, answer, err
}

// send sends an event as socket.js does: every parameter is a text.
func send(t *testing.T, conn *websocket.Conn, event string, parameters ...string) {
	t.Helper()
	if err := conn.WriteJSON(map[string]any{"type": event, "payload": append([]string{}, parameters...)}); err != nil {
		t.Fatal(err)
	}
}

// expect reads until event comes with exactly payload, as JSON.
func expect(t *testing.T, conn *websocket.Conn, event, payload string) {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		var got socket.Event
		if err := conn.ReadJSON(&got); err != nil {
			t.Fatalf("no %s %s: %v", event, payload, err)
		}
		if got.Type == event && string(got.Payload) == payload {
			return
		}
	}
}

func TestTheHubNeedsALogin(t *testing.T) {
	_, url := serve(t)
	if _, answer, err := connect(t, url, ""); err == nil || answer == nil || answer.StatusCode != http.StatusUnauthorized {
		t.Fatalf("connected without a login: answer %v, error %v; want 401", answer, err)
	}
}

func TestTheWallIsLive(t *testing.T) {
	hub, url := serve(t)
	adaContext, adaToken := login(t, "Ada")
	_, boToken := login(t, "Bo")
	missed, err := messagemodel.Post(adaContext, forms.MessageForm{Content: " hej "})
	if err != nil {
		t.Fatal(err)
	}

	ada, _, err := connect(t, url, adaToken)
	if err != nil {
		t.Fatal(err)
	}
	send(t, ada, "join", "0")
	payload, _ := json.Marshal([]messagemodel.Payload{missed.Payload()})
	if missed.Payload().Content != "hej" || missed.Payload().Author != "Ada" {
		t.Fatalf("payload = %+v", missed.Payload())
	}
	expect(t, ada, "message", string(payload)) // came before the page connected
	expect(t, ada, "online", `[["Ada"]]`)

	bo, _, err := connect(t, url, boToken)
	if err != nil {
		t.Fatal(err)
	}
	send(t, bo, "join", "1")
	expect(t, ada, "online", `[["Ada","Bo"]]`)

	send(t, bo, "typing")
	expect(t, ada, "typing", `["Bo"]`)

	hub.AppReceiver(channels.Socket{Message: "message", Data: map[string]any{"payload": missed.Payload()}})
	expect(t, ada, "message", string(payload))
	expect(t, bo, "message", string(payload))

	bo.Close()
	expect(t, ada, "online", `[["Ada"]]`)
}
```
