package rows

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"strings"
	"sync"
	"testing"

	. "github.com/nicklasjeppesen/going_internal/super/db"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

// Test keys: 32 equal bytes, never used for anything else.
var (
	firstKey  = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	secondKey = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
)

type Patient struct {
	ActiveRecord[*Patient]
	Name  string `json:"name"`
	Cpr   string `json:"-"`
	Phone string `json:"phone"`
}

func (_patient Patient) DB(ctx context.Context) *Patient {
	patient := &_patient
	patient.Table = "patients"
	patient.Columns = Columns{
		"name":      &patient.Name,
		"cpr":       Encrypted(&patient.Cpr),
		"cpr_index": BlindIndex(&patient.Cpr),
		"phone":     Encrypted(&patient.Phone),
	}
	patient.ParentDB = CreateORM(ctx, patient)
	return patient
}

func setupPatients(t *testing.T) *sql.DB {
	t.Helper()
	pool := setup(t)
	t.Setenv("DB_ENCRYPTION_KEYS", firstKey)
	execute(t, pool, `CREATE TABLE patients (id INTEGER PRIMARY KEY, name TEXT, cpr TEXT, cpr_index TEXT UNIQUE, phone TEXT`+timestamps)
	return pool
}

func savePatient(t *testing.T, name, cpr string) *Patient {
	t.Helper()
	patient := Patient{}.DB(context.Background())
	patient.Name, patient.Cpr, patient.Phone = name, cpr, "12345678"
	saved, err := patient.Save()
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func TestEncryptedRoundTrip(t *testing.T) {
	pool := setupPatients(t)
	ctx := context.Background()
	savePatient(t, "Anna", "010203-1234")
	savePatient(t, "Bo", "æøå 💊")

	stored := text(t, pool, `SELECT group_concat(cpr || cpr_index || phone) FROM patients`)
	if strings.Contains(stored, "010203") || strings.Contains(stored, "12345678") || !strings.HasPrefix(stored, "v1:") {
		t.Errorf("stored = %s", stored)
	}
	if got := text(t, pool, `SELECT count(DISTINCT phone) FROM patients`); got != "2" {
		t.Error("the same text must not be encrypted to the same value twice")
	}
	for range 2 { // the second time after an Update
		query := Patient{}.DB(ctx).OrderBy("id")
		rows := query.Get()
		if query.Err() != nil || rows[0].Cpr != "010203-1234" || rows[1].Cpr != "æøå 💊" || rows[1].Phone != "12345678" {
			t.Fatalf("rows = %v, error = %v", rows, query.Err())
		}
		if err := rows[0].Update(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWhereEncrypted(t *testing.T) {
	setupPatients(t)
	ctx := context.Background()
	savePatient(t, "Anna", "1")
	savePatient(t, "Bo", "2")

	found := Patient{}.DB(ctx).WhereEncrypted("cpr", "2").First()
	if found.Err() != nil || found.Name != "Bo" {
		t.Fatalf("found %q, error = %v", found.Name, found.Err())
	}
	if count, err := (Patient{}).DB(ctx).Where("name", "Anna").WhereEncrypted("cpr", "2").Count(); err != nil || count != 0 {
		t.Errorf("count = %d, error = %v", count, err)
	}

	found.Cpr = "3" // the index follows the property
	if err := found.Update(); err != nil {
		t.Fatal(err)
	}
	for cpr, want := range map[string]bool{"2": false, "3": true} {
		if exists, err := (Patient{}).DB(ctx).WhereEncrypted("cpr", cpr).Exists(); err != nil || exists != want {
			t.Errorf("exists %s = %v, error = %v", cpr, exists, err)
		}
	}
}

func TestSearchingEncryptedColumnsFailsClearly(t *testing.T) {
	pool := setupPatients(t)
	ctx := context.Background()
	savePatient(t, "Anna", "1")

	for name, query := range map[string]func() *Patient{
		"Where":                  func() *Patient { return Patient{}.DB(ctx).Where("cpr", "1") },
		"Where with table":       func() *Patient { return Patient{}.DB(ctx).Where("patients.cpr", "1") },
		"Where on the index":     func() *Patient { return Patient{}.DB(ctx).Where("cpr_index", "1") },
		"WhereIn":                func() *Patient { return Patient{}.DB(ctx).WhereIn("cpr", []any{"1"}) },
		"Or":                     func() *Patient { return Patient{}.DB(ctx).Where("name", "Anna").Or("cpr", "1") },
		"OrderBy":                func() *Patient { return Patient{}.DB(ctx).OrderBy("cpr") },
		"OrderByDesc":            func() *Patient { return Patient{}.DB(ctx).OrderByDesc("cpr") },
		"no BlindIndex":          func() *Patient { return Patient{}.DB(ctx).WhereEncrypted("phone", "12345678") },
		"not Encrypted":          func() *Patient { return Patient{}.DB(ctx).WhereEncrypted("name", "Anna") },
		"unknown column":         func() *Patient { return Patient{}.DB(ctx).WhereEncrypted("nope", "1") },
		"WhereEncrypted nothing": func() *Patient { return Patient{}.DB(ctx).WhereEncrypted("cpr", "") },
	} {
		if first := query().First(); first.Err() == nil || first.Any() {
			t.Errorf("%s: First: %v", name, first.Err())
		}
		list := query()
		if rows := list.Get(); list.Err() == nil || len(rows) != 0 {
			t.Errorf("%s: Get: %d rows, %v", name, len(rows), list.Err())
		}
		if _, err := query().Count(); err == nil {
			t.Errorf("%s: Count: want an error", name)
		}
		if _, err := query().Exists(); err == nil {
			t.Errorf("%s: Exists: want an error", name)
		}
		// Without its condition this would delete every row.
		if err := query().Delete(); err == nil {
			t.Errorf("%s: Delete: want an error", name)
		}
	}
	if _, err := (Patient{}).DB(ctx).CountBy("cpr"); err == nil {
		t.Error("CountBy: want an error")
	}
	if got := text(t, pool, `SELECT count(*) FROM patients`); got != "1" {
		t.Fatalf("rows = %s, want 1", got)
	}
	if count, err := (Patient{}).DB(ctx).WhereNotNull("cpr").Count(); err != nil || count != 1 {
		t.Errorf("WhereNotNull still works: %d, %v", count, err)
	}
}

func TestEncryptedNullAndEmpty(t *testing.T) {
	pool := setupPatients(t)
	ctx := context.Background()
	execute(t, pool, `INSERT INTO patients (name) VALUES ('Anna')`)

	patient := Patient{}.DB(ctx).First()
	patient.Name = "Anne"
	if err := patient.Update(); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, `SELECT (cpr IS NULL) + (cpr_index IS NULL) + (phone IS NULL) FROM patients`); got != "3" {
		t.Errorf("NULL columns = %s, want 3", got)
	}

	// Empty texts have no index, so they don't break its UNIQUE.
	savePatient(t, "Bo", "")
	savePatient(t, "Cy", "")
	if got := text(t, pool, `SELECT count(*) FROM patients WHERE cpr_index IS NULL`); got != "3" {
		t.Errorf("rows without an index = %s, want 3", got)
	}
}

func TestBlindIndexAddedLaterIsFilledByUpdate(t *testing.T) {
	pool := setupPatients(t)
	ctx := context.Background()
	savePatient(t, "Anna", "1")
	execute(t, pool, `UPDATE patients SET cpr_index = NULL`)
	if err := (Patient{}).DB(ctx).First().Update(); err != nil {
		t.Fatal(err)
	}
	if !(Patient{}).DB(ctx).WhereEncrypted("cpr", "1").First().Any() {
		t.Error("want the row to be found again")
	}
}

func TestKeyRotation(t *testing.T) {
	pool := setupPatients(t)
	ctx := context.Background()
	savePatient(t, "Anna", "1")
	old := text(t, pool, `SELECT cpr FROM patients`)

	t.Setenv("DB_ENCRYPTION_KEYS", secondKey+", "+firstKey)
	patient := Patient{}.DB(ctx).WhereEncrypted("cpr", "1").First()
	if patient.Err() != nil || patient.Cpr != "1" {
		t.Fatalf("with both keys: cpr = %q, error = %v", patient.Cpr, patient.Err())
	}
	if err := patient.Update(); err != nil { // now with the second key
		t.Fatal(err)
	}
	if keyId := func(stored string) string { return strings.Split(stored, ":")[1] }; keyId(old) == keyId(text(t, pool, `SELECT cpr FROM patients`)) {
		t.Error("Update must encrypt with the first key in the list")
	}
	t.Setenv("DB_ENCRYPTION_KEYS", secondKey)
	if patient := (Patient{}).DB(ctx).WhereEncrypted("cpr", "1").First(); patient.Err() != nil || patient.Cpr != "1" {
		t.Errorf("without the old key: cpr = %q, error = %v", patient.Cpr, patient.Err())
	}
}

func TestUnreadableEncryptedValuesAreNotOverwritten(t *testing.T) {
	for name, damage := range map[string]func(t *testing.T, pool *sql.DB){
		"key is missing": func(t *testing.T, pool *sql.DB) { t.Setenv("DB_ENCRYPTION_KEYS", secondKey) },
		"no keys":        func(t *testing.T, pool *sql.DB) { t.Setenv("DB_ENCRYPTION_KEYS", "") },
		"plain text":     func(t *testing.T, pool *sql.DB) { execute(t, pool, `UPDATE patients SET cpr = '010203-1234'`) },
		"changed": func(t *testing.T, pool *sql.DB) {
			execute(t, pool, `UPDATE patients SET cpr = substr(cpr, 1, 20) || 'AAAA' || substr(cpr, 25)`)
		},
		"from another column": func(t *testing.T, pool *sql.DB) { execute(t, pool, `UPDATE patients SET cpr = phone`) },
	} {
		t.Run(name, func(t *testing.T) {
			pool := setupPatients(t)
			savePatient(t, "Anna", "010203-1234")
			damage(t, pool)
			const columns = `SELECT cpr || cpr_index FROM patients`
			before := text(t, pool, columns)

			patient := Patient{}.DB(context.Background()).First()
			if patient.Err() == nil || !strings.Contains(patient.Err().Error(), "patients.cpr") || patient.Cpr != "" || patient.Name != "Anna" {
				t.Errorf("name = %q, cpr = %q, error = %v", patient.Name, patient.Cpr, patient.Err())
			}
			if strings.Contains(patient.Err().Error(), "010203") {
				t.Error("the error must not contain the value")
			}
			if err := patient.Update(); err == nil {
				t.Error("Update: want an error")
			}
			if text(t, pool, columns) != before {
				t.Error("the stored value was overwritten")
			}
		})
	}
}

func TestSaveNeedsUsableKeys(t *testing.T) {
	pool := setupPatients(t)
	for _, keys := range []string{"", "secret", firstKey + ",secret", base64.StdEncoding.EncodeToString([]byte("too short"))} {
		t.Setenv("DB_ENCRYPTION_KEYS", keys)
		patient := Patient{}.DB(context.Background())
		patient.Cpr = "1"
		_, err := patient.Save()
		if err == nil || !strings.Contains(err.Error(), "DB_ENCRYPTION_KEYS") || strings.Contains(err.Error(), "secret") {
			t.Errorf("keys %q: %v", keys, err)
		}
	}
	if got := text(t, pool, `SELECT count(*) FROM patients`); got != "0" {
		t.Errorf("rows = %s", got)
	}
}

func TestEncryptedInParallel(t *testing.T) {
	setupPatients(t)
	savePatient(t, "Anna", "1")
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			if patient := (Patient{}).DB(context.Background()).WhereEncrypted("cpr", "1").First(); patient.Cpr != "1" {
				t.Errorf("cpr = %q, error = %v", patient.Cpr, patient.Err())
			}
		})
	}
	group.Wait()
}
