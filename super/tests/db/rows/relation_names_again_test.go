package rows

import (
	"slices"
	"sync"
	"testing"

	relations "github.com/nicklasjeppesen/going_internal/super/db/relationship"
)

// The name of a relation is only looked for in the call stack the first time a
// place in the code asks for it. These tests ask more than once.

// Relations built on each other, deeper than the part of the stack that is
// remembered.
func (team *Team) Deep1() *relations.HasManyRelation[*Member] { return team.Members() }
func (team *Team) Deep2() *relations.HasManyRelation[*Member] { return team.Deep1() }
func (team *Team) Deep3() *relations.HasManyRelation[*Member] { return team.Deep2() }
func (team *Team) Deep4() *relations.HasManyRelation[*Member] { return team.Deep3() }
func (team *Team) Deep5() *relations.HasManyRelation[*Member] { return team.Deep4() }
func (team *Team) Deep6() *relations.HasManyRelation[*Member] { return team.Deep5() }
func (team *Team) Deep7() *relations.HasManyRelation[*Member] { return team.Deep6() }
func (team *Team) Deep8() *relations.HasManyRelation[*Member] { return team.Deep7() }
func (team *Team) Deep9() *relations.HasManyRelation[*Member] { return team.Deep8().Where("id", 2) }

func TestRelationNamesAskedForAgain(t *testing.T) {
	ctx := setupNames(t)
	for range 3 {
		team := Team{}.DB(ctx).With("Members", "Annas", "OldAnnas", "Deep4", "Deep9").Where("id", 1).First()
		if names := loadedNames(team.RelationshipsHolder); !slices.Equal(names, []string{"Annas", "Deep4", "Deep9", "Members", "OldAnnas"}) {
			t.Fatalf("kept under %v", names)
		}
		for range 3 {
			got := []int{len(team.Members().Items()), len(team.Annas().Items()), len(team.OldAnnas().Items()), len(team.Deep4().Items()), len(team.Deep9().Items())}
			if !slices.Equal(got, []int{3, 1, 1, 3, 1}) {
				t.Fatalf("members, annas, old annas, deep 4, deep 9 = %v", got)
			}
		}
	}
}

// The same line asks for the relation of two models.
func TestRelationNamesOfTwoModelsInOnePlace(t *testing.T) {
	ctx := setupNames(t)
	team := Team{}.DB(ctx).With("Members").Where("id", 1).First()
	club := Club{}.DB(ctx).With("Members").Where("id", 2).First()
	for range 3 {
		for want, model := range map[int]interface {
			Members() *relations.HasManyRelation[*Member]
		}{3: team, 2: club} {
			if got := len(model.Members().Items()); got != want {
				t.Fatalf("%T has %d members, want %d", model, got, want)
			}
		}
	}
}

func TestRelationNamesFromManyRequests(t *testing.T) {
	ctx := setupNames(t)
	var work sync.WaitGroup
	for range 16 {
		work.Go(func() {
			for range 100 {
				team := Team{}.DB(ctx).With("Members", "OldAnnas").Where("id", 1).First()
				if members, annas := len(team.Members().Items()), len(team.OldAnnas().Items()); members != 3 || annas != 1 {
					t.Errorf("%d members and %d annas", members, annas)
				}
			}
		})
	}
	work.Wait()
}
