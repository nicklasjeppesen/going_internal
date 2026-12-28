package relationship

import (
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

type whereCondition struct {
	column string
	values []any
}

type nullCondition struct {
	column string
	isNull bool
}

type orderCondition struct {
	column string
	desc   bool
}

// QueryModifiers contains where/whereIn/OrderBy conditions that are applied to the relation entity (T)
// This allow filtering and sorting to be implemented
type QueryModifiers[T IDB[T], R any] struct {
	self     R
	wheres   []whereCondition
	wheresIn []whereCondition
	nulls    []nullCondition
	orderBys []orderCondition
}

func (q *QueryModifiers[T, R]) newQueryModifiers(self R) {
	q.self = self
}

func (q *QueryModifiers[T, R]) Where(column string, values ...any) R {
	q.wheres = append(q.wheres, whereCondition{column: column, values: values})
	return q.self
}

func (q *QueryModifiers[T, R]) WhereIn(column string, values []any) R {
	q.wheresIn = append(q.wheresIn, whereCondition{column: column, values: values})
	return q.self
}

// WhereNull keeps the related rows where column is NULL.
func (q *QueryModifiers[T, R]) WhereNull(column string) R {
	q.nulls = append(q.nulls, nullCondition{column: column, isNull: true})
	return q.self
}

// WhereNotNull keeps the related rows where column has a value.
func (q *QueryModifiers[T, R]) WhereNotNull(column string) R {
	q.nulls = append(q.nulls, nullCondition{column: column, isNull: false})
	return q.self
}

func (q *QueryModifiers[T, R]) OrderBy(column string) R {
	q.orderBys = append(q.orderBys, orderCondition{column: column, desc: false})
	return q.self
}

func (q *QueryModifiers[T, R]) OrderByDesc(column string) R {
	q.orderBys = append(q.orderBys, orderCondition{column: column, desc: true})
	return q.self
	//sreturn belong
}

// Apply runs the stored conditions on query/T and returns the (chainable) query, ready for .Get().
func (q *QueryModifiers[T, R]) Apply(query T) T {
	for _, w := range q.wheres {
		query = query.Where(w.column, w.values...)
	}

	for _, w := range q.wheresIn {
		query = query.WhereIn(w.column, w.values)
	}

	for _, condition := range q.nulls {
		if condition.isNull {
			query = query.WhereNull(condition.column)
		} else {
			query = query.WhereNotNull(condition.column)
		}
	}

	for _, o := range q.orderBys {
		if o.desc {
			query = query.OrderByDesc(o.column)
		} else {
			query = query.OrderBy(o.column)
		}
	}

	for _, o := range q.orderBys {
		if o.desc {
			query = query.OrderByDesc(o.column)
		} else {
			query = query.OrderBy(o.column)
		}
	}

	return query
}
