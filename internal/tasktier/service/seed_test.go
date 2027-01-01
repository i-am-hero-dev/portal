package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/service"
	"iamhero.dev/internal/tasktier/service/mocks"
	"iamhero.dev/pkg/actor"
)

// A seed that the project cannot have never reaches the storage, so it moves no generation
// and the prediction that is pending still writes. A refused one leaves the task in hand.
func TestRecordSeed(t *testing.T) {
	withSecurity := tasktier.Set{{Name: "fix", Describe: "a small repair"}, {Name: "security", Describe: "a risk"}}
	for name, c := range map[string]struct {
		repo         string
		set          tasktier.Set
		writes, took bool
	}{
		"written":                          {repo: "acme/shop", set: withSecurity, writes: true, took: true},
		"refused by the storage":           {repo: "acme/shop", set: withSecurity, writes: true},
		"the tier left the set":            {repo: "acme/shop", set: withSecurity[:1]},
		"the repo went, or came back bare": {set: withSecurity},
	} {
		t.Run(name, func(t *testing.T) {
			_, tasks, task, sets := newValueSvc(t, c.repo)
			sets.user = &tasktier.UserRow{Tiers: c.set}
			writer := mocks.NewSeedWriter(t)
			// No expectation: moving a generation outside the seed's own write fails the test.
			runs := mocks.NewPredictedWriter(t)
			svc, err := service.New(service.Config{Sets: sets, Reads: noReads(t), Repos: repoName(t, c.repo), Logger: zap.NewNop(), Tasks: struct {
				tasktier.TaskWriter
				service.PredictedWriter
				service.SeedWriter
			}{tasks, runs, writer}})
			require.NoError(t, err)
			if c.writes {
				writer.EXPECT().ApplySeed(mock.Anything, task.ID, mock.Anything, mock.MatchedBy(func(ch *tasktier.Change) bool {
					return ch.By == tasktier.BySystem && ch.Reason == tasktier.SeedReason
				})).Return(c.took, nil).Once()
			}

			wrote, err := svc.RecordSeed(ctxAs(actor.TypeSystem), task, "security")
			assert.Equal(t, !c.writes, err != nil, "%v", err)
			assert.Equal(t, c.took, wrote)
			if !c.took {
				assert.Nil(t, task.Tier)
				return
			}
			assert.Equal(t, "security", task.Tier.Predicted)
			assert.NotEmpty(t, task.Tier.PredictedGen)
		})
	}
}
