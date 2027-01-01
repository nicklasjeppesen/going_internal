package drivers

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"log/slog"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	types "github.com/nicklasjeppesen/going_internal/super/db/types"
	"github.com/nicklasjeppesen/going_internal/super/logging"
)

// statement is a query's table, conditions, ordering and limit, and how they
// are written as SQL. The SQLite and Postgres drivers share it.
//
// Values are always sent as parameters. Column names and operators can't be, so
// they are checked instead: a name that isn't one makes the query fail before
// it is sent. That way ?sort=… from a request can go into OrderBy without being
// SQL injection.
type statement struct {
	Conditions []string // joined with AND
	Params     []any

	table       string
	scope       string // a condition every query on the table has, such as deleted_at IS NULL
	orderBy     []string
	withLimit   bool
	limit       int
	withOffSet  bool
	offSet      int
	lockClause  string
	groupStarts []int // where in Conditions the groups being written begin

	placeholder      string // what a parameter's number is written after
	offSetNeedsLimit bool   // the database has no OFFSET without LIMIT
	statementError   error  // why the query can't be sent

	// longList is a condition for a WhereIn with too many values for a parameter
	// each: what comes after the column, with %s for the one parameter, and what
	// that parameter is.
	longList func(values any) (condition string, parameter any)
}

// ─── Names ───────────────────────────────────────────────────────────────────

// columnName is a column, maybe with its table or schema in front (users.name),
// and maybe quoted ("order").
var columnName = regexp.MustCompile(`^(?:[\pL_][\pL\pN_$]*|"[^"\x00]+")(?:\.(?:[\pL_][\pL\pN_$]*|"[^"\x00]+"))*$`)

// comparisons are the operators Where takes.
var comparisons = map[string]bool{
	"=": true, "==": true, "!=": true, "<>": true, "<": true, "<=": true, ">": true, ">=": true,
	"LIKE": true, "NOT LIKE": true, "ILIKE": true, "NOT ILIKE": true, "GLOB": true, "NOT GLOB": true,
	"SIMILAR TO": true, "NOT SIMILAR TO": true, "REGEXP": true, "NOT REGEXP": true, "MATCH": true,
	"~": true, "~*": true, "!~": true, "!~*": true,
	"IS": true, "IS NOT": true, "IS DISTINCT FROM": true, "IS NOT DISTINCT FROM": true,
	"@>": true, "<@": true, "&&": true, "?": true, "@@": true,
}

// reject makes the query fail instead of running without what was wrong: a
// Delete without its condition would delete every row.
func (statement *statement) reject(err error) {
	if statement.statementError == nil {
		statement.statementError = err
		slog.Error("query rejected", "error", err)
	}
}

func (statement *statement) checkColumn(column string) bool {
	if columnName.MatchString(column) {
		return true
	}
	statement.reject(fmt.Errorf("db: %s: %q is not a column name", statement.table, column))
	return false
}

// checkColumns is an error when one of the columns to write isn't a name.
func (statement *statement) checkColumns(columns []string) error {
	for _, column := range columns {
		if !columnName.MatchString(column) {
			return fmt.Errorf("db: %s: %q is not a column name", statement.table, column)
		}
	}
	return nil
}

// ─── Conditions ──────────────────────────────────────────────────────────────

// parameter adds value to the parameters and returns what stands for it.
func (statement *statement) parameter(value any) string {
	statement.Params = append(statement.Params, inUTC(value))
	return statement.placeholder + strconv.Itoa(len(statement.Params))
}

func (statement *statement) and(condition string) {
	statement.Conditions = append(statement.Conditions, condition)
}

// or makes condition an alternative to the condition right before it, and to
// nothing else: a AND b with "or c" is a AND (b OR c). An Or therefore never
// lets rows through that an earlier Where keeps out, such as another user's.
func (statement *statement) or(condition string) {
	last := len(statement.Conditions) - 1
	if last < statement.groupStart() {
		statement.and(condition) // there is nothing to be an alternative to
		return
	}
	statement.Conditions[last] = "(" + statement.Conditions[last] + " OR " + condition + ")"
}

func (statement *statement) where(column string, input []any) {
	var operator string
	var value any
	switch len(input) {
	case 1:
		operator, value = "=", input[0]
	case 2:
		text, _ := input[0].(string)
		operator, value = strings.ToUpper(strings.Join(strings.Fields(text), " ")), input[1]
		if !comparisons[operator] {
			statement.reject(fmt.Errorf("db: Where(%q): %#v is not an operator", column, input[0]))
			return
		}
	default:
		statement.reject(fmt.Errorf("db: Where(%q) takes a value, or an operator and a value, not %d values", column, len(input)))
		return
	}
	if statement.checkColumn(column) {
		statement.and(column + " " + operator + " " + statement.parameter(value))
	}
}

func (statement *statement) orWhere(column string, value any) {
	if statement.checkColumn(column) {
		statement.or(column + " = " + statement.parameter(value))
	}
}

func (statement *statement) whereIn(column string, values []any) {
	if !statement.checkColumn(column) {
		return
	}
	if len(values) == 0 {
		// Avoid invalid SQL like "IN ()": nothing matches an empty list.
		statement.and("1 = 0")
		return
	}
	if list, ok := sameType(values); ok && len(values) > maxListParameters {
		condition, parameter := statement.longList(list)
		statement.and(column + " " + fmt.Sprintf(condition, statement.parameter(parameter)))
		return
	}
	parameters := make([]string, len(values))
	for index, value := range values {
		parameters[index] = statement.parameter(value)
	}
	statement.and(column + " IN (" + strings.Join(parameters, ", ") + ")")
}

// maxListParameters is how many values a WhereIn sends as parameters of their
// own. A statement can have 32766 of them on SQLite and 65535 on Postgres, and
// With has one per row it loads the relation for, so a longer list is sent as
// one parameter.
const maxListParameters = 1000

// sameType is values as an []int64, []float64 or []string. NULLs are left out,
// since IN never matches them. ok is false when the values are of other types,
// or of different ones.
func sameType(values []any) (list any, ok bool) {
	var numbers []int64
	var decimals []float64
	var texts []string
	for _, value := range values {
		if value == nil {
			continue
		}
		if _, convertsItself := value.(driver.Valuer); convertsItself {
			return nil, false
		}
		switch reflected := reflect.ValueOf(value); reflected.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			numbers = append(numbers, reflected.Int())
		case reflect.Float64:
			if math.IsNaN(reflected.Float()) || math.IsInf(reflected.Float(), 0) {
				return nil, false
			}
			decimals = append(decimals, reflected.Float())
		case reflect.String:
			if !utf8.ValidString(reflected.String()) {
				return nil, false
			}
			texts = append(texts, reflected.String())
		default:
			return nil, false
		}
	}
	switch {
	case decimals == nil && texts == nil:
		return numbers, true
	case numbers == nil && texts == nil:
		return decimals, true
	case numbers == nil && decimals == nil:
		return texts, true
	}
	return nil, false
}

func (statement *statement) whereNull(column, condition string) {
	if statement.checkColumn(column) {
		statement.and(column + " " + condition)
	}
}

// groupStart is where the innermost group being written begins.
func (statement *statement) groupStart() int {
	if len(statement.groupStarts) == 0 {
		return 0
	}
	return statement.groupStarts[len(statement.groupStarts)-1]
}

// BeginGroup_ starts a group: the conditions until EndGroup_ belong together.
func (statement *statement) BeginGroup_() {
	statement.groupStarts = append(statement.groupStarts, len(statement.Conditions))
}

// EndGroup_ puts the group's conditions in parentheses, as one condition. With
// or it is an alternative to the condition before it. An empty group adds
// nothing.
func (statement *statement) EndGroup_(or bool) {
	start := statement.groupStart()
	statement.groupStarts = statement.groupStarts[:len(statement.groupStarts)-1]
	if start == len(statement.Conditions) {
		return
	}
	group := "(" + strings.Join(statement.Conditions[start:], " AND ") + ")"
	statement.Conditions = statement.Conditions[:start]
	if or {
		statement.or(group)
	} else {
		statement.and(group)
	}
}

// ─── Table, ordering and limit ───────────────────────────────────────────────

func (statement *statement) SetTable(table string) {
	statement.table = table
}

// SetScope_ sets a condition that is added to the query's own when it is sent.
// It is SQL, so never make it from user input. An empty one removes it.
func (statement *statement) SetScope_(condition string) {
	statement.scope = condition
}

func (statement *statement) OrderBy_(column string) {
	if statement.checkColumn(column) {
		statement.orderBy = append(statement.orderBy, column+" ASC")
	}
}

func (statement *statement) OrderByDesc_(column string) {
	if statement.checkColumn(column) {
		statement.orderBy = append(statement.orderBy, column+" DESC")
	}
}

func (statement *statement) Limit_(max int) {
	statement.withLimit, statement.limit = true, max
}

func (statement *statement) OffSet_(max int) {
	statement.withOffSet, statement.offSet = true, max
}

// IsLimited_ is true when the query has a condition or a limit of its own. A
// rejected query counts as limited: it is never sent.
func (statement *statement) IsLimited_() bool {
	return len(statement.Conditions) > 0 || statement.withLimit || statement.withOffSet || statement.statementError != nil
}

// conditionsOnly is a copy of query without its ordering, limit and lock.
func conditionsOnly(query statement) statement {
	copied := query
	copied.Conditions, copied.Params = slices.Clone(query.Conditions), slices.Clone(query.Params)
	copied.orderBy, copied.groupStarts, copied.lockClause = nil, nil, ""
	copied.withLimit, copied.limit, copied.withOffSet, copied.offSet = false, 0, false, 0
	return copied
}

// ─── Times ───────────────────────────────────────────────────────────────────

// Times are in UTC, both the ones Going sends (InUTC) and the ones the database
// makes, such as DEFAULT CURRENT_TIMESTAMP (on Postgres see postgresDSN).
//
// SQLite keeps a time as text and compares it as text: "10:30+01:00" comes after
// "09:45", although it is before it. A Postgres TIMESTAMP has no time zone: the
// clock's time is stored as it is, and read back as UTC.

// inUTC is value, with a time moved to UTC. It is the same moment.
func inUTC(value any) any {
	switch moment := value.(type) {
	case time.Time:
		return moment.UTC()
	case *time.Time:
		if moment != nil {
			return moment.UTC()
		}
	case sql.NullTime:
		moment.Time = moment.Time.UTC()
		return moment
	}
	return value
}

// InUTC is values with their times moved to UTC.
func InUTC(values []any) []any {
	converted := make([]any, len(values))
	for index, value := range values {
		converted[index] = inUTC(value)
	}
	return converted
}

// parseTime reads text with the first of formats that fits it.
func parseTime(text string, formats []string) (time.Time, error) {
	for _, format := range formats {
		if parsed, err := time.ParseInLocation(format, text, time.UTC); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("can't read %q into a time.Time", text)
}

// ─── SQL ─────────────────────────────────────────────────────────────────────

// whereSQL is " WHERE …", or nothing when there are no conditions.
func (statement *statement) whereSQL() string {
	conditions := statement.Conditions
	if statement.scope != "" {
		conditions = append(slices.Clone(conditions), statement.scope)
	}
	if len(conditions) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(conditions, " AND ")
}

// matchingSQL is whereSQL for UPDATE and DELETE. They have no LIMIT, so with a
// limit or an offset the rows are chosen by a SELECT.
func (statement *statement) matchingSQL() string {
	if statement.withLimit || statement.withOffSet {
		return " WHERE id IN (" + statement.selectSQL([]string{"id"}) + ")"
	}
	return statement.whereSQL()
}

func (statement *statement) selectSQL(columns []string) string {
	query := fmt.Sprintf("SELECT %s FROM %s", strings.Join(columns, ","), statement.table) + statement.whereSQL()
	if len(statement.orderBy) > 0 {
		query += " ORDER BY " + strings.Join(statement.orderBy, ", ")
	}
	if statement.withLimit {
		query += " LIMIT " + strconv.Itoa(statement.limit)
	} else if statement.withOffSet && statement.offSetNeedsLimit {
		query += " LIMIT -1"
	}
	if statement.withOffSet {
		query += " OFFSET " + strconv.Itoa(statement.offSet)
	}
	if statement.lockClause != "" {
		query += " " + statement.lockClause
	}
	return query
}

// firstSQL is selectSQL for one row, whatever the query's own limit is.
func (statement *statement) firstSQL(columns []string) string {
	one := *statement
	one.withLimit, one.limit = true, 1
	return one.selectSQL(columns)
}

// deleteSQL deletes the rows the query matches.
func (statement *statement) deleteSQL() string {
	return "DELETE FROM " + statement.table + statement.matchingSQL()
}

// updateSQL sets columns to values on the rows the query matches, and returns
// the parameters of both the conditions and the values.
func (statement *statement) updateSQL(columns []string, values []any) (string, []any) {
	written := *statement
	written.Params = slices.Clone(statement.Params)
	assignments := make([]string, len(columns))
	for index, column := range columns {
		assignments[index] = column + " = " + written.parameter(values[index])
	}
	return fmt.Sprintf("UPDATE %s SET %s", statement.table, strings.Join(assignments, ", ")) + statement.matchingSQL(), written.Params
}

// updateRows runs an UPDATE. That no row was there to update is an error, and
// errors.Is(err, sql.ErrNoRows) finds it: what was written would otherwise be
// lost without a word.
func updateRows(ctx context.Context, _db types.DBTX, table, query string, parameters []any) error {
	defer logging.Query(ctx, time.Now(), query)
	done, err := TakeTurn(ctx, _db)
	if err != nil {
		return fmt.Errorf("update %s: %w", table, err)
	}
	defer done()
	result, err := _db.ExecContext(ctx, query, parameters...)
	if err != nil {
		return fmt.Errorf("update %s: %w", table, err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("update %s: %w", table, err)
	}
	if updated == 0 {
		return fmt.Errorf("update %s: the row doesn't exist: %w", table, sql.ErrNoRows)
	}
	return nil
}

// scanTargets are count pointers to an any, for reading a row into.
func scanTargets(count int) []any {
	both := make([]any, 2*count) // one slice, since this is made for every row
	values, pointers := both[:count:count], both[count:]
	for i := range values {
		pointers[i] = &values[i]
	}
	return pointers
}
