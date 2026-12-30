// Package model is what the relations need to know about a model, but apps don't.
//
// The db package imports the relationship package, so relationship can't call db.
// As exported methods on ActiveRecord these would show up on every model of every
// app. Instead db sets them here, and Go only lets the packages in super/db
// import this one.
package model

import "reflect"

var (
	// CopyRow is another model of the same row, with the same values. It is set
	// by the db package.
	CopyRow func(row any) any

	// Type is the type of the model that parent is or belongs to, such as *User,
	// or nil when it isn't an ActiveRecord. It is set by the db package.
	Type func(parent any) reflect.Type
)
