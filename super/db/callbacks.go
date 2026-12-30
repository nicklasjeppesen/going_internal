package db

import (
	"context"
	"errors"
	"fmt"
	"reflect"
)

// Callbacks.
//
// A model can have methods that run right before it is written:
//
//	func (user *User) BeforeSave(ctx context.Context) error {
//		user.Email = strings.ToLower(strings.TrimSpace(user.Email))
//		return nil
//	}
//
// Save runs BeforeSave and then BeforeCreate. Update runs BeforeSave and then
// BeforeUpdate. Delete on a loaded model runs BeforeDelete. What they change on
// the model is written, and an error stops the write before the database is
// touched. Delete on a query runs none: the rows are never loaded.
//
// ctx is the one the model was made with, so what a callback reads or writes
// with it joins the transaction the model is in.
//
// Use them to keep the row itself right: normalise a text, set a default, make
// a slug, refuse a value. There are no After callbacks: for what should happen
// because of the change, such as sending a mail, Record an event or use
// AfterCommit.

// BeforeSaver is a model with a callback for both Save and Update.
type BeforeSaver interface {
	BeforeSave(ctx context.Context) error
}

// BeforeCreator is a model with a callback for Save.
type BeforeCreator interface {
	BeforeCreate(ctx context.Context) error
}

// BeforeUpdater is a model with a callback for Update.
type BeforeUpdater interface {
	BeforeUpdate(ctx context.Context) error
}

// BeforeDeleter is a model with a callback for Delete.
type BeforeDeleter interface {
	BeforeDelete(ctx context.Context) error
}

// runCallbacks runs the named callbacks the model has, in order, until one
// returns an error.
func (parent *ParentDB[T]) runCallbacks(names ...string) error {
	if parent.inCallback {
		// It would call itself until the program ran out of stack.
		return errors.New("a callback can't save, update or delete its own model")
	}
	parent.inCallback = true
	defer func() { parent.inCallback = false }()

	model := any(*parent.dbChild)
	for _, name := range names {
		callback, err := callbackOf(model, name)
		if err != nil {
			return err
		}
		if callback == nil {
			continue
		}
		if err := callback(parent.GetCtx()); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

// callbackOf is the model's callback, or nil when it has none. A method with
// the name but another signature is an error: it would silently never run.
func callbackOf(model any, name string) (func(context.Context) error, error) {
	switch name {
	case "BeforeSave":
		if callback, ok := model.(BeforeSaver); ok {
			return callback.BeforeSave, nil
		}
	case "BeforeCreate":
		if callback, ok := model.(BeforeCreator); ok {
			return callback.BeforeCreate, nil
		}
	case "BeforeUpdate":
		if callback, ok := model.(BeforeUpdater); ok {
			return callback.BeforeUpdate, nil
		}
	case "BeforeDelete":
		if callback, ok := model.(BeforeDeleter); ok {
			return callback.BeforeDelete, nil
		}
	}
	if _, exists := reflect.TypeOf(model).MethodByName(name); exists {
		return nil, fmt.Errorf("%T.%s must be a func(context.Context) error", model, name)
	}
	return nil, nil
}
