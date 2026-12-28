package rows

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	. "github.com/nicklasjeppesen/going_internal/super/db"
	relations "github.com/nicklasjeppesen/going_internal/super/db/relationship"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

type Status string

const (
	StatusLead   Status = "lead"
	StatusActive Status = "active"
)

type Priority int64

const (
	PriorityLow Priority = iota + 1
	PriorityHigh
)

type Level int

type Address struct {
	Street string `json:"street"`
	City   string `json:"city"`
}

type Customer struct {
	ActiveRecord[*Customer]
	Name      string         `json:"name"`
	Status    Status         `json:"status"`
	Priority  Priority       `json:"priority"`
	Level     Level          `json:"level"`
	Address   Address        `json:"address"`
	Tags      []string       `json:"tags"`
	Settings  map[string]any `json:"settings"`
	Number    int64          `json:"number"`
	DeletedAt *time.Time     `json:"deleted_at"`
	Nickname  *string        `json:"nickname"`
	Discount  *float64       `json:"discount"`
	Newsmail  *bool          `json:"newsmail"`
	ProjectId *int64         `json:"project_id"`
	Code      string         `json:"code"`
}

func (_customer Customer) DB(ctx context.Context) *Customer {
	customer := &_customer
	customer.Table = "customers"
	customer.Columns = Columns{
		"name":       &customer.Name,
		"status":     Enum(&customer.Status, StatusLead, StatusActive),
		"priority":   Enum(&customer.Priority, PriorityLow, PriorityHigh),
		"level":      Enum(&customer.Level, 0, 1, 2),
		"address":    JSON(&customer.Address),
		"tags":       JSON(&customer.Tags),
		"settings":   JSON(&customer.Settings),
		"number":     JSON(&customer.Number),
		"deleted_at": Nullable(&customer.DeletedAt),
		"nickname":   Nullable(&customer.Nickname),
		"discount":   Nullable(&customer.Discount),
		"newsmail":   Nullable(&customer.Newsmail),
		"project_id": Nullable(&customer.ProjectId),
		"code":       upperCase{&customer.Code},
	}
	customer.ParentDB = CreateORM(ctx, customer)
	return customer
}

func (customer *Customer) Project() *relations.BelongsTo[*Project] {
	return customer.BelongsTo(Project{}.DB(customer.GetCtx()))
}

// upperCase is a cast an app could write itself. It writes bytes, which can't
// be compared with ==.
type upperCase struct{ field *string }

func (cast upperCase) ToDatabase() (any, error) {
	if *cast.field == "bad" {
		return nil, errors.New("bad code")
	}
	return []byte(strings.ToUpper(*cast.field)), nil
}

func (cast upperCase) FromDatabase(value any) error {
	switch text := value.(type) {
	case nil:
		*cast.field = ""
	case string:
		*cast.field = strings.ToLower(text)
	case []byte:
		*cast.field = strings.ToLower(string(text))
	}
	return nil
}

const customersTable = `CREATE TABLE customers (id INTEGER PRIMARY KEY, name TEXT, status TEXT, priority INTEGER, level INTEGER,
	address TEXT, tags JSON, settings TEXT, number JSON, deleted_at TIMESTAMP, nickname TEXT, discount REAL, newsmail BOOLEAN, project_id INTEGER, code TEXT` + timestamps

func newCustomer(ctx context.Context) *Customer {
	customer := Customer{}.DB(ctx)
	customer.Name, customer.Status, customer.Priority = "Anna", StatusLead, PriorityHigh
	return customer
}

func TestCastsSurviveARoundTrip(t *testing.T) {
	pool := setup(t)
	execute(t, pool, customersTable)
	ctx := context.Background()

	deletedAt, nickname, discount, newsmail, projectId := time.Date(2026, 12, 28, 1, 2, 3, 0, time.UTC), "", 0.0, false, int64(0)
	full := newCustomer(ctx)
	full.Level = 2
	full.Address = Address{"Nygade 1", "Aarhus"}
	full.Tags = []string{"vip", "news"}
	full.Settings = map[string]any{"dark": true}
	full.Number = 5
	full.DeletedAt, full.Nickname, full.Discount, full.Newsmail, full.ProjectId = &deletedAt, &nickname, &discount, &newsmail, &projectId
	full.Code = "ab"
	if _, err := full.Save(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, `SELECT status || priority || level || address || tags || number || code FROM customers`); got != `lead22{"street":"Nygade 1","city":"Aarhus"}["vip","news"]5AB` {
		t.Errorf("stored = %s", got)
	}

	for range 2 { // the second time after an Update that changed nothing
		query := Customer{}.DB(ctx)
		loaded := query.Get()[0]
		if query.Err() != nil {
			t.Fatal(query.Err())
		}
		if !loaded.DeletedAt.Equal(deletedAt) {
			t.Errorf("deleted_at = %v", loaded.DeletedAt)
		}
		for name, pair := range map[string][2]any{
			"status":   {loaded.Status, full.Status},
			"priority": {loaded.Priority, full.Priority},
			"level":    {loaded.Level, full.Level},
			"address":  {loaded.Address, full.Address},
			"tags":     {loaded.Tags, full.Tags},
			"settings": {loaded.Settings, full.Settings},
			"number":   {loaded.Number, full.Number},
			"nickname": {loaded.Nickname, full.Nickname},
			"discount": {loaded.Discount, full.Discount},
			"newsmail": {loaded.Newsmail, full.Newsmail},
			"project":  {loaded.ProjectId, full.ProjectId},
			"code":     {loaded.Code, full.Code},
		} {
			if !reflect.DeepEqual(pair[0], pair[1]) {
				t.Errorf("%s = %v, want %v", name, pair[0], pair[1])
			}
		}
		if err := loaded.Update(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNilIsNullBothWays(t *testing.T) {
	pool := setup(t)
	execute(t, pool, customersTable)
	ctx := context.Background()
	if _, err := newCustomer(ctx).Save(); err != nil {
		t.Fatal(err)
	}
	const nulls = `SELECT (tags IS NULL) + (settings IS NULL) + (deleted_at IS NULL) + (nickname IS NULL) + (discount IS NULL) + (newsmail IS NULL) + (project_id IS NULL) FROM customers`
	if got := text(t, pool, nulls); got != "7" {
		t.Fatalf("NULL columns = %s, want 7", got)
	}

	customer := Customer{}.DB(ctx).First()
	nickname := "An"
	for _, value := range []*string{&nickname, nil} {
		customer.Nickname = value
		if err := customer.Update(); err != nil {
			t.Fatal(err)
		}
		loaded := Customer{}.DB(ctx).First()
		if !reflect.DeepEqual(loaded.Nickname, value) || loaded.DeletedAt != nil {
			t.Fatalf("nickname = %v, deleted_at = %v", loaded.Nickname, loaded.DeletedAt)
		}
	}
}

func TestEnumRejectsOtherValuesBeforeWriting(t *testing.T) {
	pool := setup(t)
	execute(t, pool, customersTable)
	ctx := context.Background()

	unset := Customer{}.DB(ctx)
	_, err := unset.Save()
	if err == nil || !strings.Contains(err.Error(), "column status") || !strings.Contains(err.Error(), "column priority") {
		t.Errorf("Save without status and priority: %v", err)
	}
	if err != nil && strings.Contains(err.Error(), "column level") {
		t.Errorf("0 is listed for level: %v", err)
	}
	if got := text(t, pool, `SELECT count(*) FROM customers`); got != "0" {
		t.Errorf("rows = %s", got)
	}

	customer := newCustomer(ctx)
	if _, err := customer.Save(); err != nil {
		t.Fatal(err)
	}
	customer.Status = "nonsense"
	if err := customer.Update(); err == nil {
		t.Error("Update with an unknown status: want an error")
	}
	if got := text(t, pool, `SELECT status FROM customers`); got != "lead" {
		t.Errorf("status = %s", got)
	}
}

func TestEnumReadsOldValuesAndNull(t *testing.T) {
	pool := setup(t)
	execute(t, pool, customersTable)
	execute(t, pool, `INSERT INTO customers (status, priority) VALUES ('retired', NULL)`)
	customer := Customer{}.DB(context.Background()).First()
	if customer.Err() != nil || customer.Status != "retired" {
		t.Fatalf("status = %q, error = %v", customer.Status, customer.Err())
	}
	customer.Status = StatusActive
	if err := customer.Update(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, `SELECT priority FROM customers`); got != "NULL" {
		t.Errorf("priority = %s, want it to stay NULL", got)
	}
}

func TestEnumConstantsInWhere(t *testing.T) {
	pool := setup(t)
	execute(t, pool, customersTable)
	execute(t, pool, `INSERT INTO customers (status, priority) VALUES ('lead', 1), ('active', 2)`)
	ctx := context.Background()
	if got := (Customer{}).DB(ctx).Where("status", StatusActive).Get(); len(got) != 1 {
		t.Errorf("active = %d", len(got))
	}
	if got := (Customer{}).DB(ctx).Where("priority", ">", PriorityLow).Get(); len(got) != 1 {
		t.Errorf("above low = %d", len(got))
	}
}

func TestUnreadableValueIsReportedAndNotOverwritten(t *testing.T) {
	pool := setup(t)
	execute(t, pool, customersTable)
	execute(t, pool, `INSERT INTO customers (name, status, priority, address) VALUES ('Anna', 'lead', 1, '{broken')`)
	ctx := context.Background()

	query := Customer{}.DB(ctx)
	if rows := query.Get(); len(rows) != 1 || rows[0].Name != "Anna" {
		t.Fatal("want the row with what could be read")
	}
	if err := query.Err(); err == nil || !strings.Contains(err.Error(), "customers.address") {
		t.Errorf("Get: %v", err)
	}

	customer := Customer{}.DB(ctx).First()
	if customer.Err() == nil {
		t.Error("First: want an error")
	}
	if err := customer.Update(); err == nil {
		t.Error("Update: want an error")
	}
	if got := text(t, pool, `SELECT address FROM customers`); got != "{broken" {
		t.Errorf("address = %s", got)
	}
	customer.Address.City = "Aarhus"
	if err := customer.Update(); err != nil {
		t.Errorf("Update after setting it: %v", err)
	}
}

func TestOwnCastError(t *testing.T) {
	pool := setup(t)
	execute(t, pool, customersTable)
	customer := newCustomer(context.Background())
	customer.Code = "bad"
	if _, err := customer.Save(); err == nil || !strings.Contains(err.Error(), "bad code") {
		t.Errorf("Save: %v", err)
	}
}

func TestNullableForeignKey(t *testing.T) {
	pool := setup(t)
	execute(t, pool, customersTable)
	execute(t, pool, `INSERT INTO projects (name) VALUES ('p')`)
	execute(t, pool, `INSERT INTO customers (project_id) VALUES (1), (NULL)`)
	query := Customer{}.DB(context.Background()).With("Project").OrderBy("id")
	rows := query.Get()
	if query.Err() != nil {
		t.Fatal(query.Err())
	}
	if rows[0].Project().Item().Name != "p" || rows[1].Project().Item().Any() {
		t.Error("want project p on the first customer only")
	}
}

func TestCastsInToJson(t *testing.T) {
	setup(t)
	customer := newCustomer(context.Background())
	customer.Address.City = "Aarhus"
	deletedAt := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	customer.DeletedAt = &deletedAt
	encoded, err := json.Marshal(customer.ToJson())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"status":"lead"`, `"priority":2`, `"address":{"city":"Aarhus","street":""}`, `"deleted_at":"2026-12-28T00:00:00Z"`, `"nickname":null`} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("%s is missing in %s", want, encoded)
		}
	}
}
