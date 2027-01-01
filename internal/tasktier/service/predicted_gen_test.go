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

// A name can be predicted only in a project with a confirmed repo whose set has it.
func TestCanPredict(t *testing.T) {
	withSecurity := tasktier.Set{{Name: "fix", Describe: "a small repair"}, {Name: "security", Describe: "a risk"}}
	for name, c := range map[string]struct {
		repo string
		set  tasktier.Set
		want bool
	}{
		"repo and tier":     {repo: "acme/shop", set: withSecurity, want: true},
		"no such tier":      {repo: "acme/shop", set: withSecurity[:1]},
		"no confirmed repo": {set: withSecurity},
	} {
		t.Run(name, func(t *testing.T) {
			svc, _, task, sets := newValueSvc(t, c.repo)
			sets.user = &tasktier.UserRow{Tiers: c.set}
			can, err := svc.CanPredict(ctxAs(actor.TypeSystem), task, "security")
			require.NoError(t, err)
			assert.Equal(t, c.want, can)
		})
	}
}

// A prediction is written under its own run, and the task in hand changes only when the
// storage took it: a newer run may have been there first.
func TestRecordPredictedGen(t *testing.T) {
	for name, takes := range map[string]bool{"written": true, "a newer run was first": false} {
		t.Run(name, func(t *testing.T) {
			_, tasks, task, sets := newValueSvc(t, "acme/shop")
			writer := mocks.NewPredictedWriter(t)
			svc, err := service.New(service.Config{Sets: sets, Reads: noReads(t), Repos: repoName(t, "acme/shop"), Logger: zap.NewNop(), Tasks: struct {
				tasktier.TaskWriter
				service.PredictedWriter
			}{tasks, writer}})
			require.NoError(t, err)
			writer.EXPECT().ApplyPredictedIfNewer(mock.Anything, task.ID, "g2", mock.MatchedBy(func(ch *tasktier.Change) bool {
				return ch.Kind == tasktier.KindPredicted && ch.By == tasktier.BySystem && ch.Reason == "small" && assert.ObjectsAreEqual([]string{"fix"}, ch.Names)
			})).Return(takes, nil).Once()

			wrote, err := svc.RecordPredictedGen(ctxAs(actor.TypeSystem), task, "g2", "fix", "small")
			require.NoError(t, err)
			assert.Equal(t, takes, wrote)
			assert.Empty(t, tasks.changes, "nothing goes past the guarded write")
			if !takes {
				assert.Nil(t, task.Tier)
				return
			}
			assert.Equal(t, []string{"fix", "g2"}, []string{task.Tier.Predicted, task.Tier.PredictedGen})
		})
	}
}
