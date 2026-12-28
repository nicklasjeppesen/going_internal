package drivers

import (
	"context"
	"fmt"
	"time"

	types "github.com/nicklasjeppesen/going_internal/super/db/types"
	"github.com/nicklasjeppesen/going_internal/super/logging"
)

// Counting, shared by the SQLite and Postgres drivers: the query's conditions
// (Where, WhereIn, Or, WhereGroup) are kept; ordering, limit, offset and locks are not.

// countSQL is "SELECT <what> FROM table WHERE …".
func (statement *statement) countSQL(what string) string {
	return fmt.Sprintf("SELECT %s FROM %s", what, statement.table) + statement.whereSQL()
}

// count runs SELECT COUNT(*).
func (statement *statement) count(ctx context.Context, _db types.DBTX) (int64, error) {
	if statement.statementError != nil {
		return 0, statement.statementError
	}
	query := statement.countSQL("COUNT(*)")
	defer logging.Query(ctx, time.Now(), query)
	var n int64
	if err := _db.QueryRowContext(ctx, query, statement.Params...).Scan(&n); err != nil {
		return 0, fmt.Errorf("count %s: %w", statement.table, err)
	}
	return n, nil
}

// exists runs SELECT EXISTS (SELECT 1 … LIMIT 1).
func (statement *statement) exists(ctx context.Context, _db types.DBTX) (bool, error) {
	if statement.statementError != nil {
		return false, statement.statementError
	}
	query := "SELECT EXISTS (" + statement.countSQL("1") + " LIMIT 1)"
	defer logging.Query(ctx, time.Now(), query)
	var found bool
	if err := _db.QueryRowContext(ctx, query, statement.Params...).Scan(&found); err != nil {
		return false, fmt.Errorf("exists %s: %w", statement.table, err)
	}
	return found, nil
}

// countBy runs SELECT column, COUNT(*) … GROUP BY column.
func (statement *statement) countBy(ctx context.Context, _db types.DBTX, column string) (map[any]int64, error) {
	if !statement.checkColumn(column) || statement.statementError != nil {
		return nil, statement.statementError
	}
	query := statement.countSQL(column+", COUNT(*)") + " GROUP BY " + column
	defer logging.Query(ctx, time.Now(), query)
	rows, err := _db.QueryContext(ctx, query, statement.Params...)
	if err != nil {
		return nil, fmt.Errorf("count %s by %s: %w", statement.table, column, err)
	}
	defer rows.Close()
	out := map[any]int64{}
	for rows.Next() {
		var key any
		var n int64
		if err := rows.Scan(&key, &n); err != nil {
			return nil, fmt.Errorf("count %s by %s: %w", statement.table, column, err)
		}
		if b, ok := key.([]byte); ok {
			key = string(b)
		}
		out[key] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("count %s by %s: %w", statement.table, column, err)
	}
	return out, nil
}

func (parent *SQLite) Count_(_db types.DBTX) (int64, error) {
	return parent.count(parent.ctx, _db)
}

func (parent *SQLite) Exists_(_db types.DBTX) (bool, error) {
	return parent.exists(parent.ctx, _db)
}

func (parent *SQLite) CountBy_(_db types.DBTX, column string) (map[any]int64, error) {
	return parent.countBy(parent.ctx, _db, column)
}

func (parent *PostgresDB) Count_(_db types.DBTX) (int64, error) {
	return parent.count(parent.ctx, _db)
}

func (parent *PostgresDB) Exists_(_db types.DBTX) (bool, error) {
	return parent.exists(parent.ctx, _db)
}

func (parent *PostgresDB) CountBy_(_db types.DBTX, column string) (map[any]int64, error) {
	return parent.countBy(parent.ctx, _db, column)
}
