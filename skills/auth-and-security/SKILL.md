---
name: auth-and-security
description: Handles login and database sessions, CSRF, roles and permissions, private or tenant-scoped data, public pages, rate limiting, security headers, secrets, outside requests (SSRF) and untrusted HTML in a Going app. Use when working on login, a protected or public page, a permission check, data shared between users, uploads, outside URLs or secrets.
---

# Auth, permissions and security

Going's docs: `.agents/skills/writing-going-apps/scripts/going-docs.sh middleware` (and `security`, `session`,
`auth`).

## Login and sessions

- **The template has its own session login**, not Going's JWT login: a row per browser in
  `sessions` with the token stored only as its SHA-256 hash, valid for `usermodel.SessionTTL`, and a cookie
  (`middleware.SessionCookie`, `HttpOnly`, `Secure`, `SameSite=Lax`) with the token. `usermodel.CheckLogin` →
  `user.StartSession` logs in, `usermodel.FromSession` reads the cookie, `usermodel.EndSession` logs out this
  browser only. Don't use `r.Auth()` or `middleware.JWTMiddleware`: they need `users.sessiontoken`, which the
  sessions migration drops.
- **`middleware.AuthMiddleware` is last in the web middleware group**, so every page needs a login by default; it
  puts the user in the context (`current.User(ctx)`, `current.UserID(ctx)`, `usermodel.Current(ctx)`), so models
  and listeners read it without HTTP. Without a login a page redirects to `login?next=…`, a `fetch` call gets 401
  JSON and htmx an `HX-Redirect`. Never check the login inside an action.
- **The pages that need no login are listed by route name** in `middleware.publicRoutes` (home, health, login,
  register; later password reset, invitation, signed feeds). Keep the list short; a route with a `{field}` needs a
  prefix check there instead.
- `?next=` only ever sends to a path in the app (`forms.LoginForm.NextPath`), never to another site.
- Websocket routes are not behind the web middleware group: a hub that needs a login reads the session cookie
  itself.
- Rate-limit login, password reset and anything that sends a mail or a code (`middleware.RateLimit`), per account
  and per IP. A "forgot password" form answers the same whether the email exists or not; its link is a random token
  stored as a hash, used once, valid for a short time.
- **Passwords** are hashed with `security.HashPassword` and checked with `security.CheckPasswordhash`, never compared
  or stored any other way. A password can have any length (from v0.1.22); keep `max=200` in the forms.
- **`APP_KEY`** signs and encrypts Going's session cookie (flash, errors, old input). `app.Start()` stops when it is
  missing, or is only a comment: `.env` reads `APP_KEY= # text` as the key `# text`. Code that runs without `Start()`,
  like a test, gets a random key. The template's logins are rows in `sessions` and don't use it.
- Never log secrets, passwords, tokens or codes. Mark secret row fields `json:"-"` and `hidden:"true"`.
- Links in mails use a configured public URL, never the request's Host.

## CSRF (checked against v0.1.30)

- `middleware.CsrfMiddleware` is in the web middleware group. Forms include `{{csrf_token .}}`; JS `fetch` POSTs
  send `csrf_token` in the body (form-encoded or JSON).
- Going's CSRF cookie lasts one hour from the first page. `CsrfCookieMiddleware` (before it, in `middleware/csrf.go`)
  extends it while the app is used. Before v0.1.30 it was also needed for `Path=/`.
- Going only puts the token in the request context on safe methods (GET, HEAD), so a page rendered straight from a
  POST failed in `{{csrf_token .}}`; `CsrfContextMiddleware` (after it) copies the cookie into the context for
  other methods. Remove the two when Going fixes this (`upgrading-going`).
- `middleware.Cors` goes on the group that other sites may call, before any login check: the browser's question first
  (an `OPTIONS` request, without cookies) goes through the route's middlewares, never to its action.

## Roles and permissions

- Give each user one role, and a role a fixed list of permissions defined as constants (they are stored, so **never
  rename one**). Admin can do everything and can't be removed; there is always at least one active admin.
- Check a permission in one place: a model function like `usermodel.Can(ctx, usermodel.CreateProjects)` in the
  controller (answer 403 before validating), and the same check in a template to hide the button.
- Who may manage whom is a model method (`user.MayManage(other)`), never decided in a controller.
- Authentication is not authorization, and validation is not authorization: check access on every protected
  action.

## Data that belongs to someone

- When data belongs to a team, a project or a tenant, the rule for who sees it lives in **one** model function
  (`Sees(ctx, teamID)` / `AccessOf(ctx)`) and is applied where things are read, never in controllers.
- Put such things under their parent in the URL (`/teams/{team}/posts/{id}`) and **look the thing up inside that
  parent** (`postmodel.Find(ctx, team, id)`): a thing from another team simply isn't found (404, so nobody learns it
  exists). A middleware can answer 404 for the parent before any controller runs.
- Every read across parents (dashboards, search, calendars, pickers) filters with the same rule. A model that
  writes into a parent chosen in a form checks access itself, since form rules have no user.
- Jobs have no user in ctx; decide what they may see on purpose.
- A test that opens every page as a user without access and fails if private data shows catches the read you
  forgot (see `testing-going-apps`).

## Public pages and feeds

- A public page (a shared view, a feed) is reached through a random token stored encrypted or as a hash, which can
  be turned off or replaced, or through a link signed with `APP_KEY` (HMAC per scope). Never expose one unsigned.
- A public page shows the least it can: no people, no descriptions, no links into the app.

## Outside requests, secrets and HTML

- **Never fetch a URL the client supplied** (SSRF). Outside requests go to fixed hosts. If a feature needs a
  user's URL (a calendar subscription), allow only public `https`, check the resolved IP is not
  private/loopback/link-local when you dial, re-check redirects, and cap the size and time.
- Secrets the app stores (API keys, tokens, passwords for outside services) and sensitive personal data go in an
  `Encrypted` column (`database-and-models`), hidden with `json:"-"`. The app's own secrets are read from the
  environment, never committed. Users' passwords are hashed, not encrypted.
- Escape everything in templates; use `template.HTML` only for markup you built from escaped parts, or that you
  sanitized (e.g. bluemonday) before storing and again before showing.
- HTML from outside (mail) is sanitized and shown only in a sandboxed iframe with a strict CSP; never render it
  directly in a page.
- Serve uploads inline only for safe types (images, PDF, plain text) with `X-Content-Type-Options: nosniff`;
  everything else (HTML, SVG) as a download.
- Add `middleware.SecurityHeaders`.
- Never commit `.env`, `cert.pem`, `key.pem`, databases, uploads or `tmp/`.
