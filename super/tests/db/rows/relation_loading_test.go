package rows

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	. "github.com/nicklasjeppesen/going_internal/super/db"
	relations "github.com/nicklasjeppesen/going_internal/super/db/relationship"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

// ─── Models ──────────────────────────────────────────────────────────────────

// Member has a relation of every kind.
type Member struct {
	ActiveRecord[*Member]
	Name   string
	TeamId int64
}

func (_member Member) DB(ctx context.Context) *Member {
	member := &_member
	member.Table = "members"
	member.Columns = Columns{"name": &member.Name, "team_id": &member.TeamId}
	member.ParentDB = CreateORM(ctx, member)
	return member
}

func (member *Member) Team() *relations.BelongsTo[*Team] {
	return member.BelongsTo(Team{}.DB(member.GetCtx()))
}

func (member *Member) TeamWithMembers() *relations.BelongsTo[*Team] {
	return member.BelongsTo(Team{}.DB(member.GetCtx()).With("Members"))
}

func (member *Member) Skills() *relations.BelongsToManyRelation[*Skill] {
	return member.BelongsToMany(Skill{}.DB(member.GetCtx())).Pivots("level", "place")
}

func (member *Member) SkillsByPlace() *relations.BelongsToManyRelation[*Skill] {
	return member.Skills().OrderByPivot("place")
}

type Team struct {
	ActiveRecord[*Team]
	Name string
}

func (_team Team) DB(ctx context.Context) *Team {
	team := &_team
	team.Table = "teams"
	team.Columns = Columns{"name": &team.Name}
	team.ParentDB = CreateORM(ctx, team)
	return team
}

func (team *Team) Members() *relations.HasManyRelation[*Member] {
	return team.HasMany(Member{}.DB(team.GetCtx()))
}

// Annas is a relation built on another one.
func (team *Team) Annas() *relations.HasManyRelation[*Member] {
	return team.Members().Where("name", "Anna")
}

// Describe is no relation, so the relations it asks for keep their own names.
func (team *Team) Describe() int { return len(team.Members().Items()) }

type Skill struct {
	ActiveRecord[*Skill]
	Name string
}

func (_skill Skill) DB(ctx context.Context) *Skill {
	skill := &_skill
	skill.Table = "skills"
	skill.Columns = Columns{"name": &skill.Name}
	skill.ParentDB = CreateORM(ctx, skill)
	return skill
}

// Badge belongs to a Member or a Team.
type Badge struct {
	ActiveRecord[*Badge]
	HolderType string
	HolderId   int64
}

func (_badge Badge) DB(ctx context.Context) *Badge {
	badge := &_badge
	badge.Table = "badges"
	badge.Columns = Columns{"holder_type": &badge.HolderType, "holder_id": &badge.HolderId}
	badge.ParentDB = CreateORM(ctx, badge)
	return badge
}

func (badge *Badge) Holder() *relations.BelongsToMorphRelation[IRepository] {
	return badge.BelongsToMorph([]IRepository{Member{}.DB(badge.GetCtx()), Team{}.DB(badge.GetCtx())}, "holder")
}

func setupRelations(t *testing.T) *sql.DB {
	t.Helper()
	pool := setup(t)
	execute(t, pool, `CREATE TABLE teams (id INTEGER PRIMARY KEY, name TEXT`+timestamps)
	execute(t, pool, `CREATE TABLE members (id INTEGER PRIMARY KEY, name TEXT, team_id INTEGER`+timestamps)
	execute(t, pool, `CREATE TABLE skills (id INTEGER PRIMARY KEY, name TEXT`+timestamps)
	execute(t, pool, `CREATE TABLE member_skill (member_id INTEGER, skill_id INTEGER, level TEXT, place INTEGER)`)
	execute(t, pool, `CREATE TABLE badges (id INTEGER PRIMARY KEY, holder_type TEXT, holder_id INTEGER`+timestamps)
	return pool
}

func skillNames(member *Member) string {
	var out []string
	for _, skill := range member.Skills().Items() {
		out = append(out, fmt.Sprintf("%s:%v", skill.Name, skill.Pivots["level"]))
	}
	return strings.Join(out, " ")
}

// ─── Transactions ────────────────────────────────────────────────────────────

func TestBelongsToIsInTheTransaction(t *testing.T) {
	setupRelations(t)
	err := Transaction(context.Background(), func(ctx context.Context) error {
		team, err := Team{Name: "new"}.DB(ctx).Save()
		if err != nil {
			return err
		}
		if _, err := (Member{TeamId: team.Id}).DB(ctx).Save(); err != nil {
			return err
		}
		if name := (Member{}).DB(ctx).With("Team").First().Team().Item().Name; name != "new" {
			t.Errorf("First: team = %q", name)
		}
		if name := (Member{}).DB(ctx).With("Team").Get()[0].Team().Item().Name; name != "new" {
			t.Errorf("Get: team = %q", name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestWithTxCoversRowsAndRelations(t *testing.T) {
	pool := setupRelations(t)
	execute(t, pool, `INSERT INTO teams (id, name) VALUES (1, 'before')`)
	transaction, err := pool.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(`INSERT INTO members (name, team_id) VALUES ('Anna', 1)`); err != nil {
		t.Fatal(err)
	}
	team := Team{}.DB(context.Background()).WithTx(transaction).With("Members").Get()[0]
	if len(team.Members().Items()) != 1 {
		t.Error("the relation doesn't see the transaction's row")
	}
	team.Name = "after"
	if err := team.Update(); err != nil {
		t.Fatal(err)
	}
	if err := transaction.Rollback(); err != nil {
		t.Fatal(err)
	}
	if name := text(t, pool, `SELECT name FROM teams`); name != "before" {
		t.Errorf("after the rollback, name = %s", name)
	}
}

// ─── BelongsTo ───────────────────────────────────────────────────────────────

func TestNestedWithThroughBelongsTo(t *testing.T) {
	pool := setupRelations(t)
	execute(t, pool, `INSERT INTO teams (id) VALUES (1), (2)`)
	execute(t, pool, `INSERT INTO members (team_id) VALUES (1), (1), (2), (NULL)`)
	members := Member{}.DB(context.Background()).With("TeamWithMembers").OrderBy("id").Get()
	var found []int
	for _, member := range members {
		found = append(found, len(member.TeamWithMembers().Item().Members().Items()))
	}
	if !slices.Equal(found, []int{2, 2, 1, 0}) {
		t.Errorf("members of each member's team = %v", found)
	}
}

func TestBelongsToAttach(t *testing.T) {
	pool := setupRelations(t)
	execute(t, pool, `INSERT INTO teams (id, name) VALUES (1, 'old'), (2, 'new')`)
	execute(t, pool, `INSERT INTO members (id, team_id) VALUES (1, 1)`)
	ctx := context.Background()
	member := Member{}.DB(ctx).With("Team").First()

	if err := member.Team().Attach(Team{}.DB(ctx)); err == nil {
		t.Error("attaching a team that isn't saved: want an error")
	}
	if err := member.Team().Attach(Team{}.DB(ctx).Where("id", 2).First()); err != nil {
		t.Fatal(err)
	}
	if name := member.Team().Item().Name; name != "new" {
		t.Errorf("Item = %q", name)
	}
	if err := member.Update(); err != nil {
		t.Fatal(err)
	}
	if id := text(t, pool, `SELECT team_id FROM members`); id != "2" {
		t.Errorf("team_id = %s", id)
	}
}

// ─── BelongsToMany ───────────────────────────────────────────────────────────

func TestPivotValuesBelongToTheirParent(t *testing.T) {
	pool := setupRelations(t)
	execute(t, pool, `INSERT INTO members (id) VALUES (1), (2), (3)`)
	execute(t, pool, `INSERT INTO skills (id, name) VALUES (1, 'go')`)
	execute(t, pool, `INSERT INTO member_skill VALUES (1, 1, 'expert', 1), (2, 1, 'beginner', 1), (3, 1, NULL, 1)`)
	ctx := context.Background()
	members := Member{}.DB(ctx).With("Skills").OrderBy("id").Get()
	for index, want := range []string{"go:expert", "go:beginner", "go:<nil>"} {
		if got := skillNames(members[index]); got != want {
			t.Errorf("member %d: %q, want %q", index+1, got, want)
		}
	}

	// The copies are full models: they can be changed and saved on their own.
	copied := members[1].Skills().Items()[0]
	if copied.Id != 1 || copied.Created_at.IsZero() {
		t.Errorf("copy: id = %d, created_at = %v", copied.Id, copied.Created_at)
	}
	copied.Name = "golang"
	if err := copied.Update(); err != nil {
		t.Fatal(err)
	}
	if name := text(t, pool, `SELECT name FROM skills`); name != "golang" {
		t.Errorf("name = %s", name)
	}
	if name := members[0].Skills().Items()[0].Name; name != "go" {
		t.Errorf("the first member's skill became %q", name)
	}
}

func TestOrderByPivot(t *testing.T) {
	pool := setupRelations(t)
	execute(t, pool, `INSERT INTO members (id) VALUES (1), (2)`)
	execute(t, pool, `INSERT INTO skills (id, name) VALUES (1, 'a'), (2, 'b'), (3, 'c')`)
	execute(t, pool, `INSERT INTO member_skill VALUES (1, 1, 'x', 3), (1, 2, 'x', 1), (1, 3, 'x', 2), (2, 1, 'x', 1), (2, 3, 'x', 9), (1, 99, 'x', 0)`)
	names := func(member *Member) (out string) {
		for _, skill := range member.SkillsByPlace().Items() {
			out += skill.Name
		}
		return out
	}
	members := Member{}.DB(context.Background()).With("SkillsByPlace").OrderBy("id").Get()
	if got := names(members[0]) + " " + names(members[1]); got != "bca ac" {
		t.Errorf("Get: %q", got)
	}
	if got := names(Member{}.DB(context.Background()).With("SkillsByPlace").Where("id", 1).First()); got != "bca" {
		t.Errorf("First: %q", got)
	}
}

func TestAttachWithPivotData(t *testing.T) {
	pool := setupRelations(t)
	execute(t, pool, `INSERT INTO members (id) VALUES (1)`)
	member := Member{}.DB(context.Background()).First()
	if err := member.Skills().Attach(4, map[any]relations.PivotData{5: {"level": "expert"}}, map[any]map[string]any{6: {"level": "beginner"}}); err != nil {
		t.Fatal(err)
	}
	if got := text(t, pool, `SELECT group_concat(skill_id || coalesce(level, '-'), ' ') FROM (SELECT * FROM member_skill ORDER BY skill_id)`); got != "4- 5expert 6beginner" {
		t.Errorf("rows = %q", got)
	}
	for _, wrong := range []any{relations.PivotData{"level": "x"}, []int{1}, map[any]relations.PivotData{7: {"level = 1 --": "x"}}} {
		if err := member.Skills().Attach(wrong, 8); err == nil {
			t.Errorf("Attach(%v): want an error", wrong)
		}
	}
	if got := text(t, pool, `SELECT COUNT(*) FROM member_skill WHERE skill_id = 8`); got != "3" {
		t.Errorf("rows after the ones that failed = %s, want 3", got)
	}
}

// ─── Loading again ───────────────────────────────────────────────────────────

func TestLoadingAgainShowsTheRowsAsTheyAre(t *testing.T) {
	pool := setupRelations(t)
	execute(t, pool, `INSERT INTO teams (id, name) VALUES (1, 'old')`)
	execute(t, pool, `INSERT INTO members (id, team_id) VALUES (1, 1)`)
	execute(t, pool, `INSERT INTO skills (id, name) VALUES (1, 'go')`)
	execute(t, pool, `INSERT INTO member_skill VALUES (1, 1, 'x', 1)`)
	ctx := context.Background()
	team := Team{}.DB(ctx).With("Members").First()
	member := Member{}.DB(ctx).With("Team", "Skills").First()

	execute(t, pool, `INSERT INTO members (team_id) VALUES (1)`)
	execute(t, pool, `UPDATE teams SET name = 'new'`)
	execute(t, pool, `DELETE FROM member_skill`)
	team.Members().Load()
	member.Team().Load()
	member.Skills().Load()

	if got := len(team.Members().Items()); got != 2 {
		t.Errorf("HasMany: %d members, want 2", got)
	}
	if got := member.Team().Item().Name; got != "new" {
		t.Errorf("BelongsTo: %q, want new", got)
	}
	if got := len(member.Skills().Items()); got != 0 {
		t.Errorf("BelongsToMany: %d skills, want 0", got)
	}
}

// ─── Relations built on relations ────────────────────────────────────────────

// members is a type with a method that has the name of a relation, as a request
// handler often has.
type members struct{ team *Team }

func (handler members) Members() int { return len(handler.team.Annas().Items()) }

func TestRelationBuiltOnARelation(t *testing.T) {
	pool := setupRelations(t)
	execute(t, pool, `INSERT INTO teams (id) VALUES (1)`)
	execute(t, pool, `INSERT INTO members (name, team_id) VALUES ('Anna', 1), ('Bo', 1), ('Carl', 1)`)
	ctx := context.Background()
	for name, team := range map[string]*Team{
		"First": Team{}.DB(ctx).With("Members", "Annas").WithCount("Annas").First(),
		"Get":   Team{}.DB(ctx).With("Members", "Annas").WithCount("Annas").Get()[0],
	} {
		found := []int{len(team.Members().Items()), len(team.Annas().Items()), int(team.RelationCount("Annas")), team.Describe(), members{team}.Members()}
		if !slices.Equal(found, []int{3, 1, 1, 3, 1}) {
			t.Errorf("%s: members, annas, counted annas, Describe, handler = %v", name, found)
		}
		if _, ok := team.ToJson()["annas"]; !ok {
			t.Errorf("%s: ToJson has no annas", name)
		}
	}
}

// ─── BelongsToMorph ──────────────────────────────────────────────────────────

func TestMorphWithoutAnOwner(t *testing.T) {
	for name, values := range map[string]string{"NULL": "(NULL, NULL)", "no id": "('team', NULL)", "unknown type": "('planet', 1)"} {
		pool := setupRelations(t)
		execute(t, pool, `INSERT INTO badges (holder_type, holder_id) VALUES `+values)
		if err := (Badge{}).DB(context.Background()).With("Holder").First().Err(); err != nil {
			t.Errorf("First, %s: %v", name, err)
		}
		query := Badge{}.DB(context.Background()).With("Holder")
		if rows := query.Get(); len(rows) != 1 || query.Err() != nil {
			t.Errorf("Get, %s: %d rows, %v", name, len(rows), query.Err())
		}
	}
}

func TestMorphAttach(t *testing.T) {
	pool := setupRelations(t)
	execute(t, pool, `INSERT INTO teams (id, name) VALUES (7, 'blue')`)
	ctx := context.Background()
	badge := Badge{}.DB(ctx)
	if err := badge.Holder().Attach(Skill{}.DB(ctx)); err == nil {
		t.Error("attaching a model the relation doesn't have: want an error")
	}
	if err := badge.Holder().Attach(Team{}.DB(ctx)); err == nil {
		t.Error("attaching a team that isn't saved: want an error")
	}
	if err := badge.Holder().Attach(Team{}.DB(ctx).First()); err != nil {
		t.Fatal(err)
	}
	if _, err := badge.Save(); err != nil {
		t.Fatal(err)
	}
	for name, loaded := range map[string]*Badge{
		"attached": badge,
		"First":    Badge{}.DB(ctx).With("Holder").First(),
		"Get":      Badge{}.DB(ctx).With("Holder").Get()[0],
	} {
		if team, ok := loaded.Holder().Item().(*Team); !ok || team.Name != "blue" {
			t.Errorf("%s: holder = %v", name, loaded.Holder().Item())
		}
	}
}

// ─── Many rows ───────────────────────────────────────────────────────────────

func TestWithOnMoreRowsThanADatabaseHasParameters(t *testing.T) {
	const count = 33000
	pool := setupRelations(t)
	numbers := fmt.Sprintf(`WITH RECURSIVE numbers(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM numbers WHERE n < %d) `, count)
	execute(t, pool, numbers+`INSERT INTO teams (id, name) SELECT n, 'team ' || n FROM numbers`)
	execute(t, pool, numbers+`INSERT INTO members (id, team_id) SELECT n, n FROM numbers`)
	execute(t, pool, numbers+`INSERT INTO skills (id, name) SELECT n, 'skill ' || n FROM numbers`)
	execute(t, pool, numbers+`INSERT INTO member_skill SELECT n, n, 'x', 1 FROM numbers`)
	ctx := context.Background()

	query := Member{}.DB(ctx).With("Team", "Skills")
	found := query.Get()
	if query.Err() != nil || len(found) != count {
		t.Fatalf("%d members, %v", len(found), query.Err())
	}
	last := found[count-1]
	if last.Team().Item().Id != last.Id || len(last.Skills().Items()) != 1 {
		t.Errorf("the last member's team = %d, skills = %d", last.Team().Item().Id, len(last.Skills().Items()))
	}

	var names []any
	for number := range 2000 {
		names = append(names, fmt.Sprintf("team %d", number+1))
	}
	names = append(names, nil, `quote " ' \ {},`)
	if matching, err := (Team{}).DB(ctx).WhereIn("name", names).Count(); err != nil || matching != 2000 {
		t.Errorf("WhereIn with texts: %d, %v", matching, err)
	}
}
