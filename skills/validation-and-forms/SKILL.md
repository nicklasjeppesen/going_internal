---
name: validation-and-forms
description: Defines form structs and validation in a Going app — RequestBody[T] with validate tags, one form per model shared by Store and Update, custom rules in providers/rule, messages in rules.json, and handing the validated form to the model. Use when adding or changing a form, an input field, a validation rule or a message.
---

# Forms and validation

Going's docs: `.agents/skills/writing-going-apps/scripts/going-docs.sh validation` (and `request`).

- **One struct per model form** (`forms.PostForm`) in `internal/app/forms`, like Laravel's FormRequest, shared by
  Store and Update, with **every input rule as a `validate` tag**. `forms` never imports models or HTTP. Other
  request structs (not a model's) go in `internal/app/http/requests`.
- Fields need a `form:"name"` tag for HTML forms and a `json` tag for JSON.

```go
// PostForm is what a user may send for a post.
type PostForm struct {
	Title string `form:"title" json:"title" validate:"required,max=200"`
	Body  string `form:"body" json:"body" validate:"required"`
	Kind  string `form:"kind" json:"kind" validate:"oneof=note idea question"`
}
```

- The action takes `r RequestBody[forms.PostForm]`, calls `r.Validate()` and, when `result.HasError`, answers
  `Response.WithErrors(result.Errors).Back()` (a form) or 422 JSON (a fetch call). Then it hands `r.Body` to the
  model, which never re-checks it.
- A value that doesn't fit its field ("abc" in an `int64`) never reaches the action: Going sends a browser back to the
  form with the error at the field and the old input, together with the form's other errors, and answers a fetch call
  422 with `{"errors": {…}}`. The messages are those of the rules `numeric`, `boolean` and `datetime` in `rules.json`.
- **Never validate into a row** (`RequestBody[db.User]`): validate into a form and let the model copy the allowed
  fields, so a request can't set columns it shouldn't.
- **Controllers never trim input**: write a rule that rejects blank text (e.g. a custom `filled` rule that trims
  before checking), and let the model trim where it saves.
- Custom rules live in `internal/app/providers/rule` and are registered in `main.go`
  (`app.RegisterCustomRules(providerRule.RegisterCustomRule())`): cross-field rules (`after=StartsOn`), "exists"
  checks, durations. A form rule has no user: a model that writes somewhere chosen in a form still checks access
  itself (see `auth-and-security`).
- Messages live in `internal/resources/rules/rules.json`: `default_messages` per rule, and `field_messages` per
  struct name as `"<Field>.<rule>"`. Write them in the app's language.
- Don't use `dive` (Going drops per-element errors) or a struct-level `Validate()` (the error has no field key).
- An `oneof` that lists kinds must list every kind; a small test keeps it in step with the code that uses them.
- Check permissions before validating (403 first), see `auth-and-security`.
- Templates show errors from `.errors` when `.haserrors` (see `templates-and-frontend`).
