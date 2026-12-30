package rows

import (
	"context"
	"maps"
	"slices"
	"testing"

	. "github.com/nicklasjeppesen/going_internal/super/db"
	relations "github.com/nicklasjeppesen/going_internal/super/db/relationship"
	. "github.com/nicklasjeppesen/going_internal/super/db/types"
)

// What a relation loads is kept under the name of its method, and Items and Item
// find it there again. The name comes from the call stack, so these tests are
// about the ways a relation method can be written and called.

// ─── Every kind of relation ──────────────────────────────────────────────────

// Medal is a morph child: medalable_type + medalable_id point at its owner.
type Medal struct {
	ActiveRecord[*Medal]
	OwnerId   int64
	OwnerType string
}

func (_medal Medal) DB(ctx context.Context) *Medal {
	medal := &_medal
	medal.Table = "medals"
	medal.Columns = Columns{"medalable_id": &medal.OwnerId, "medalable_type": &medal.OwnerType}
	medal.ParentDB = CreateORM(ctx, medal)
	return medal
}

func (team *Team) Captain() *relations.HasOneRelation[*Member] {
	return team.HasOne(Member{}.DB(team.GetCtx())).OrderBy("id")
}

func (team *Team) Medals() *relations.HasManyMorphRelation[*Medal] {
	return team.HasManyMorph(Medal{}.DB(team.GetCtx()))
}

// ─── Ways to write one ───────────────────────────────────────────────────────

func (team *Team) Direct() *relations.HasManyRelation[*Member] {
	return relations.NewHasMany(Member{}.DB(team.GetCtx()), team)
}

func membersOf(team *Team) *relations.HasManyRelation[*Member] {
	return team.HasMany(Member{}.DB(team.GetCtx()))
}

func (team *Team) ThroughFunction() *relations.HasManyRelation[*Member] {
	return membersOf(team)
}

func (team *Team) ThroughClosure() *relations.HasManyRelation[*Member] {
	relation := func() *relations.HasManyRelation[*Member] { return team.HasMany(Member{}.DB(team.GetCtx())) }
	return relation()
}

// OldAnnas is built on a relation that is built on a relation.
func (team *Team) OldAnnas() *relations.HasManyRelation[*Member] {
	return team.Annas().WhereNotNull("id")
}

// WithoutFirst reads another relation while it is being made.
func (team *Team) WithoutFirst() *relations.HasManyRelation[*Member] {
	team.Members().Load()
	return team.HasMany(Member{}.DB(team.GetCtx())).Where("id", ">", team.Members().Items()[0].Id)
}

// Others also does, but only reads it, through a relation built on a relation.
func (team *Team) Others() *relations.HasManyRelation[*Member] {
	var annas []any
	for _, member := range team.Annas().Items() {
		annas = append(annas, member.Id)
	}
	return team.Members().Where("id", ">", int64(len(annas)))
}

// Named takes an argument, so With can't load it. It shares Members' rows.
func (team *Team) Named(name string) *relations.HasManyRelation[*Member] {
	return team.Members().Where("name", name)
}

// Teammates is a relation of another model.
func (member *Member) Teammates() *relations.HasManyRelation[*Member] {
	return member.Team().Item().Members()
}

// ClubMembers is a mixin with a relation.
type ClubMembers struct{ club *Club }

func (mixin ClubMembers) Members() *relations.HasManyRelation[*Member] {
	return mixin.club.HasMany(Member{}.DB(mixin.club.GetCtx()))
}

type Club struct {
	ActiveRecord[*Club]
	ClubMembers
	Name string
}

func (_club Club) DB(ctx context.Context) *Club {
	club := &_club
	club.Table = "teams"
	club.Columns = Columns{"name": &club.Name}
	club.ParentDB = CreateORM(ctx, club)
	club.ClubMembers = ClubMembers{club}
	return club
}

func setupNames(t *testing.T) context.Context {
	pool := setupRelations(t)
	execute(t, pool, `CREATE TABLE medals (id INTEGER PRIMARY KEY, medalable_id INTEGER, medalable_type TEXT`+timestamps)
	execute(t, pool, `INSERT INTO teams (id, name) VALUES (1, 'red'), (2, 'blue')`)
	execute(t, pool, `INSERT INTO members (id, name, team_id) VALUES (1, 'Anna', 1), (2, 'Bo', 1), (3, 'Carl', 1), (4, 'Anna', 2), (5, 'Dan', 2)`)
	execute(t, pool, `INSERT INTO medals (medalable_id, medalable_type) VALUES (1, 'team'), (1, 'team'), (2, 'team')`)
	execute(t, pool, `INSERT INTO skills (id, name) VALUES (1, 'go')`)
	execute(t, pool, `INSERT INTO member_skill VALUES (1, 1, 'expert', 1)`)
	execute(t, pool, `INSERT INTO badges (holder_type, holder_id) VALUES ('team', 1)`)
	return context.Background()
}

func loadedNames(holder map[string][]any) []string {
	return slices.Sorted(maps.Keys(holder))
}

// ─── Tests ───────────────────────────────────────────────────────────────────

// Each relation is loaded for one model and for many, is kept under its own
// name, and is found again by calling the method.
func TestRelationNames(t *testing.T) {
	ctx := setupNames(t)
	for name, test := range map[string]struct {
		count func(team *Team) int
		want  int
	}{
		"Members":         {func(team *Team) int { return len(team.Members().Items()) }, 3},
		"Annas":           {func(team *Team) int { return len(team.Annas().Items()) }, 1},
		"OldAnnas":        {func(team *Team) int { return len(team.OldAnnas().Items()) }, 1},
		"Captain":         {func(team *Team) int { return int(team.Captain().Item().Id) }, 1},
		"Medals":          {func(team *Team) int { return len(team.Medals().Items()) }, 2},
		"Direct":          {func(team *Team) int { return len(team.Direct().Items()) }, 3},
		"ThroughFunction": {func(team *Team) int { return len(team.ThroughFunction().Items()) }, 3},
		"ThroughClosure":  {func(team *Team) int { return len(team.ThroughClosure().Items()) }, 3},
	} {
		for way, team := range map[string]*Team{
			"First": Team{}.DB(ctx).With(name).Where("id", 1).First(),
			"Get":   Team{}.DB(ctx).With(name).OrderBy("id").Get()[0],
		} {
			if names := loadedNames(team.RelationshipsHolder); !slices.Equal(names, []string{name}) {
				t.Errorf("%s, %s: kept under %v", way, name, names)
			}
			if got := test.count(team); got != test.want {
				t.Errorf("%s, %s: %d, want %d", way, name, got, test.want)
			}
		}
	}
}

func TestRelationNamesOfTheOtherKinds(t *testing.T) {
	ctx := setupNames(t)
	for way, member := range map[string]*Member{
		"First": Member{}.DB(ctx).With("Team", "Skills").First(),
		"Get":   Member{}.DB(ctx).With("Team", "Skills").OrderBy("id").Get()[0],
	} {
		if names := loadedNames(member.RelationshipsHolder); !slices.Equal(names, []string{"Skills", "Team"}) {
			t.Errorf("%s: kept under %v", way, names)
		}
		if member.Team().Item().Name != "red" || len(member.Skills().Items()) != 1 {
			t.Errorf("%s: team %q, %d skills", way, member.Team().Item().Name, len(member.Skills().Items()))
		}
	}
	for way, badge := range map[string]*Badge{
		"First": Badge{}.DB(ctx).With("Holder").First(),
		"Get":   Badge{}.DB(ctx).With("Holder").Get()[0],
	} {
		if team, ok := badge.Holder().Item().(*Team); !ok || team.Name != "red" {
			t.Errorf("%s: holder = %v", way, badge.Holder().Item())
		}
	}
	for way, club := range map[string]*Club{
		"First": Club{}.DB(ctx).With("Members").First(),
		"Get":   Club{}.DB(ctx).With("Members").OrderBy("id").Get()[0],
	} {
		if got := len(club.Members().Items()); got != 3 {
			t.Errorf("%s: a mixin's relation has %d rows, want 3", way, got)
		}
	}
}

// Where a relation is asked for doesn't matter.
func TestRelationNamesFromAnywhere(t *testing.T) {
	ctx := setupNames(t)
	team := Team{}.DB(ctx).With("Members", "Annas").Where("id", 1).First()

	inClosure := func() (int, int) { return len(team.Members().Items()), len(team.Annas().Items()) }
	if members, annas := inClosure(); members != 3 || annas != 1 {
		t.Errorf("closure: %d, %d", members, annas)
	}
	found := make(chan [2]int)
	go func() { found <- [2]int{len(team.Members().Items()), len(team.Annas().Items())} }()
	if got := <-found; got != [2]int{3, 1} {
		t.Errorf("goroutine: %v", got)
	}
	members, annas := team.Members, team.Annas // as method values
	if got := [2]int{len(members().Items()), len(annas().Items())}; got != [2]int{3, 1} {
		t.Errorf("method values: %v", got)
	}
	relation := team.Annas() // made here, read later
	if got := func() int { return len(relation.Items()) }(); got != 1 {
		t.Errorf("read later: %d", got)
	}
	if got := len(team.Named("Bo").Items()); got != 3 {
		t.Errorf("a relation with an argument has %d rows, want those of Members", got)
	}
	member := Member{}.DB(ctx).With("Team").First()
	member.Team().Item().Members().Load()
	if got := len(member.Teammates().Items()); got != 3 {
		t.Errorf("another model's relation: %d", got)
	}
}

// A relation method can read the model's other relations while it makes its own.
func TestRelationThatReadsAnotherRelation(t *testing.T) {
	ctx := setupNames(t)
	team := Team{}.DB(ctx).With("WithoutFirst").Where("id", 1).First()
	if got := len(team.WithoutFirst().Items()); got != 2 {
		t.Errorf("WithoutFirst: %d, want 2", got)
	}
	if got := len(team.Members().Items()); got != 3 {
		t.Errorf("Members, loaded by WithoutFirst: %d, want 3", got)
	}

	team = Team{}.DB(ctx).With("Members", "Annas", "Others").Where("id", 1).First()
	if got := []int{len(team.Members().Items()), len(team.Annas().Items()), len(team.Others().Items())}; !slices.Equal(got, []int{3, 1, 2}) {
		t.Errorf("members, annas, others = %v, want [3 1 2]", got)
	}
}

func TestRelationsThatAreNotLoadedAreEmpty(t *testing.T) {
	ctx := setupNames(t)
	team := Team{}.DB(ctx).With("Members").First()
	if len(team.Annas().Items()) != 0 || len(team.Direct().Items()) != 0 || !team.Captain().Item().IsEmpty() {
		t.Error("a relation that isn't loaded shows the rows of another one")
	}
}
