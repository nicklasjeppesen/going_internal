package request

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"time"

	form "github.com/go-playground/form"
	"github.com/nicklasjeppesen/going_internal/super/response"
	"github.com/nicklasjeppesen/going_internal/super/validation"
)

// formErrors are the validation errors of a form with a value that doesn't fit
// its field, e.g. "abc" in a number field: field → messages, as Validate gives
// them.
type formErrors map[string][]string

func (formErrors) Error() string { return "a value in the form doesn't fit its field" }

// answerBadInput answers a request whose values can't be given to the action, so
// the action doesn't run.
//
// A form with a wrong value goes back to its page with the message at the field
// and the old input, as Response.WithErrors(…).Back() does. A caller that isn't a
// browser showing a page (fetch, an API client) gets 422 and {"errors": {…}}.
// A body over the limit is 413, and everything else is 400.
func answerBadInput(err error, w http.ResponseWriter, r *http.Request) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, "Request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	var problems formErrors
	if !errors.As(err, &problems) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "text/html") && r.Header.Get("X-Requested-With") == "" {
		response.NewResponse().WithErrors(map[string][]string(problems)).Back()(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnprocessableEntity)
	json.NewEncoder(w).Encode(map[string]any{"errors": problems})
}

// formDecoder reads every form. It remembers what the forms' structs look like,
// and is safe to use from many requests at once.
var formDecoder = form.NewDecoder()

// decodeForm puts the submitted fields in target. Values that don't fit their
// field are formErrors, together with what the rest of the form breaks of its
// validate rules, so the user sees everything at once.
func decodeForm(r *http.Request, target any) error {
	err := formDecoder.Decode(target, r.Form)
	var misfits form.DecodeErrors
	if !errors.As(err, &misfits) {
		return err
	}

	formType := reflect.TypeOf(target).Elem()
	problems := formErrors{}
	if formType.Kind() == reflect.Struct {
		if _, broken := validation.Validate(target); broken != nil {
			problems = broken
		}
	}
	for input, reason := range misfits {
		key, message := misfit(formType, input, reason)
		problems[key] = []string{message}
	}
	return problems
}

// misfit is the key and the message of a field that got a value it can't hold.
// input is the name of the field in the form. The key is the one Validate uses:
// the json name, or else the name of the Go field; a field inside another one
// ("rows[2].price") keeps the name it has in the form.
//
// The message is that of the rule the value broke (see brokenRule) in rules.json.
func misfit(formType reflect.Type, input string, reason error) (key, message string) {
	key, fieldName := input, input
	if formType.Kind() == reflect.Struct {
		for _, field := range reflect.VisibleFields(formType) {
			name, _, _ := strings.Cut(field.Tag.Get("form"), ",")
			if name == "" {
				name = field.Name
			}
			if name != input {
				continue
			}
			key, fieldName = field.Name, field.Name
			if jsonName, _, _ := strings.Cut(field.Tag.Get("json"), ","); jsonName != "" && jsonName != "-" {
				key = jsonName
			}
			break
		}
	}

	rule := brokenRule(reason)
	if rule == "" {
		return key, "Ugyldig værdi"
	}
	message, found := validation.GetFieldMessage(formType.Name(), fieldName, rule)
	if !found {
		message, found = validation.GetDefaultMessage(rule)
	}
	if !found {
		return key, "Ugyldig værdi for regel '" + rule + "'"
	}
	return key, strings.ReplaceAll(message, "{field}", fieldName)
}

// brokenRule is the validation rule that says what the form decoder's error
// does: "numeric", "boolean" or "datetime", or "" for anything else. The decoder
// has no types for its errors, only texts.
func brokenRule(reason error) string {
	var badTime *time.ParseError
	text := reason.Error()
	switch {
	case errors.As(reason, &badTime):
		return "datetime"
	case strings.HasPrefix(text, "Invalid Boolean Value"):
		return "boolean"
	case strings.HasPrefix(text, "Invalid Integer Value"),
		strings.HasPrefix(text, "Invalid Unsigned Integer Value"),
		strings.HasPrefix(text, "Invalid Float Value"):
		return "numeric"
	}
	return ""
}
