package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// A person changes the session rules while somebody who may not change them
// saves or removes the defaults. The person's rules are there afterwards.
func TestRunDefaults_RulesSurviveALimitedWriter(t *testing.T) {
	book := newDefaultBook(t)
	limited := tenant.Set(context.Background(), "alice")
	person := actor.WithPerson(limited, "alice")
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}
	// then is called after a save read everything it reads, so just before it writes.
	var then func()
	machine := &model.Runner{ID: bson.NewObjectID()}
	runners := svcmocks.NewOwnRunners(t)
	runners.EXPECT().List(mock.Anything).RunAndReturn(func(context.Context) ([]*model.Runner, error) {
		if f := then; f != nil {
			then = nil
			f()
		}
		return []*model.Runner{machine}, nil
	})
	d := service.NewRunDefaults(book.store, oneProject(t, proj), nil, runners)
	rules := func() string {
		if row := book.rows[proj.ID]; row != nil {
			return row.GoalRules
		}
		return "no row"
	}
	put := func(text string) {
		t.Helper()
		require.NoError(t, d.Set(person, &service.DefaultsInput{ProjectKey: "DEMO", GoalRules: text}))
	}
	clearRules := func() {
		t.Helper()
		require.NoError(t, d.Clear(person, "DEMO", model.DangerChoice{}))
	}
	save := func(text string, meanwhile func()) error {
		then = meanwhile
		return d.Set(limited, &service.DefaultsInput{ProjectKey: "DEMO", RunnerID: machine.ID.Hex(), GoalRules: text})
	}

	t.Run("save with the rules it read", func(t *testing.T) {
		put("A")
		require.NoError(t, save("A", nil), "unchanged rules may stand next to another default")
		require.ErrorIs(t, save("A", func() { put("B") }), service.ErrGoalRulesPerson)
		require.Equal(t, "B", rules())
	})
	t.Run("save without rules", func(t *testing.T) {
		clearRules()
		require.ErrorIs(t, save("", func() { put("B") }), service.ErrGoalRulesPerson, "a row appeared")
		require.Equal(t, "B", rules())
		clearRules()
		require.NoError(t, save("", nil), "no row: a new one")
		require.NoError(t, save("", nil), "a row without rules is replaced")
		require.ErrorIs(t, save("", func() { put("B") }), service.ErrGoalRulesPerson, "the row got rules")
		require.Equal(t, "B", rules())
	})
	t.Run("rules removed meanwhile do not come back", func(t *testing.T) {
		put("A")
		require.ErrorIs(t, save("A", clearRules), service.ErrGoalRulesPerson)
		require.Equal(t, "no row", rules())
	})
	// The two ways to remove a row: the rules appear between its read and its write,
	// or the removal happens between the read and the write of the person's save.
	removals := map[string]func() error{
		"remove":         func() error { return d.Clear(limited, "DEMO", model.DangerChoice{}) },
		"save all empty": func() error { return d.Set(limited, &service.DefaultsInput{ProjectKey: "DEMO"}) },
	}
	for name, remove := range removals {
		t.Run(name, func(t *testing.T) {
			auto := func() {
				t.Helper()
				clearRules()
				require.NoError(t, d.Set(person, &service.DefaultsInput{ProjectKey: "DEMO", Mode: model.ModeAuto}))
			}
			auto()
			book.afterRead = func() { put("B") }
			require.ErrorIs(t, remove(), service.ErrGoalRulesPerson)
			require.Equal(t, "B", rules())

			auto()
			book.afterRead = func() { require.NoError(t, remove()) }
			put("B")
			require.Equal(t, "B", rules())
			require.ErrorIs(t, remove(), service.ErrGoalRulesPerson)
		})
	}
	t.Run("two first saves at once", func(t *testing.T) {
		clearRules()
		first := func() error { return d.Set(limited, &service.DefaultsInput{ProjectKey: "DEMO", Mode: model.ModeAuto}) }
		book.afterRead = func() { require.NoError(t, first()) }
		require.NoError(t, first())
		require.Len(t, book.rows, 1)
	})
}
