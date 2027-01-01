package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// New link, hold and scenario entries keep the id of a person and none of an agent or the system.
func TestHistory_NewEntriesKeepWhoItWas(t *testing.T) {
	for name, tc := range map[string]struct {
		who actor.Actor
		id  string
	}{
		"a person":          {actor.Actor{ID: "bob", Type: actor.TypeUser}, "bob"},
		"a key of a person": {actor.Actor{ID: "tok#s1", Type: actor.TypeUser, Name: "laptop"}, "bob"},
		"an agent":          {actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "work agent"}, ""},
		"the system":        {actor.Actor{ID: "job", Type: actor.TypeSystem}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := actor.WithOwner(actor.Set(testCtx(), tc.who), "bob")
			tk := &model.Task{}

			assert.Equal(t, tc.id, signLinks(ctx, []model.LinkChange{{Label: "spec"}})[0].ByID)
			logHold(ctx, tk, false, "waits")
			assert.Equal(t, tc.id, tk.HeldLog[0].ByID)
			p, err := planOn(ctx, tk, []task.ScenarioInput{{Text: "Scenario: one\n  Then a"}})
			require.NoError(t, err)
			assert.Equal(t, tc.id, p.log[0].ByID)
			w := signDecided(ctx, &model.ScenarioWrite{Log: []model.ScenarioChange{{ID: "S1"}}})
			assert.Equal(t, tc.id, w.Log[0].ByID)
			assert.Nil(t, signDecided(ctx, nil))
		})
	}
}
