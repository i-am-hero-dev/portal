package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
)

// answerAt is the usage of one model answer at minute m.
func answerAt(m int, mdl string, out int64) model.UsageInput {
	return model.UsageInput{At: ti(m), Model: mdl, In: 1, Out: out, CacheRead: 100}
}

func (r *rig) saveUsage(t *testing.T, usage *[]model.UsageInput) {
	t.Helper()
	_, err := r.tr.Save(r.ctx, &model.TranscriptInput{SessionID: "s1", Turns: []model.TurnInput{user(1, "go")}, Usage: usage}, "mac")
	require.NoError(t, err)
}

func TestUsageForTask_SplitsASessionBetweenItsTasks(t *testing.T) {
	r := newRig(t)
	r.at(t, 0, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	r.at(t, 10, hook("PostToolUse", model.ToolReleaseTask, "HERO-1"))
	r.at(t, 12, hook("PostToolUse", model.ToolClaimTask, "HERO-2"))
	r.at(t, 30, hook("SessionEnd", "", ""))
	r.saveUsage(t, &[]model.UsageInput{
		answerAt(2, "opus", 10), answerAt(5, "opus", 20), answerAt(6, "haiku", 1),
		answerAt(11, "opus", 1000), // between the tasks: nobody's
		answerAt(15, "opus", 300),
	})

	a, err := usageForTask(r.ctx, r.tr, r.a.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, a.Sessions)
	assert.Zero(t, a.Unknown)
	require.Len(t, a.Models, 2)
	assert.Equal(t, "opus", a.Models[0].Model)
	assert.EqualValues(t, 30, a.Models[0].Out)
	assert.EqualValues(t, 200, a.Models[0].CacheRead)
	assert.Equal(t, 2, a.Models[0].Answers)
	assert.Equal(t, "haiku", a.Models[1].Model)

	b, err := usageForTask(r.ctx, r.tr, r.b.ID)
	require.NoError(t, err)
	require.Len(t, b.Models, 1)
	assert.EqualValues(t, 300, b.Models[0].Out)
}

func TestUsageForTask_HookWithoutUsageIsUnknownNotZero(t *testing.T) {
	r := newRig(t)
	r.at(t, 0, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	r.saveUsage(t, nil) // an older hook: no usage field at all

	u, err := usageForTask(r.ctx, r.tr, r.a.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, u.Sessions)
	assert.Equal(t, 1, u.Unknown)
	assert.Empty(t, u.Models)

	r.saveUsage(t, &[]model.UsageInput{}) // a new hook, no answer yet: a known zero
	u, err = usageForTask(r.ctx, r.tr, r.a.ID)
	require.NoError(t, err)
	assert.Zero(t, u.Unknown)
}

func TestUsageForTask_TaskWithoutSessions(t *testing.T) {
	r := newRig(t)
	u, err := usageForTask(r.ctx, r.tr, r.a.ID)
	require.NoError(t, err)
	assert.Zero(t, u.Sessions)
	assert.Empty(t, u.Models)
}

func TestUsageForTask_PricesKnownModelsAndCountsTheRest(t *testing.T) {
	r := newRig(t)
	r.at(t, 0, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	r.saveUsage(t, &[]model.UsageInput{
		// Opus 5.5: 1M output tokens = $20, 1M cache reads = $0.20.
		{At: ti(1), Model: "claude-opus-5-5", Out: 1_000_000, CacheRead: 1_000_000},
		{At: ti(2), Model: "claude-opus-5-5", Out: 500_000, Fast: true}, // fast: 2 x $10
		{At: ti(3), Model: "some-new-model", Out: 99},
	})
	u, err := usageForTask(r.ctx, r.tr, r.a.ID)
	require.NoError(t, err)
	assert.InDelta(t, 20.20+20, u.USD, 1e-9)
	assert.Equal(t, 1, u.UnpricedAnswers, "a model without a price is counted apart, not as $0")
	for _, m := range u.Models {
		assert.Equal(t, m.Model != "some-new-model", m.Priced, m.Model)
	}
}

// A Codex session on a priced model has a whole price; the requests of Codex's
// own reviewer, whose price is not published, make it a lower bound.
func TestUsageForTask_CodexSession(t *testing.T) {
	answers := []model.UsageInput{
		{At: ti(1), Model: "gpt-6.3-astra", In: 10_000, CacheRead: 200_000, Out: 1_000}, // $0.08 + $0.08 + $0.04
		{At: ti(2), Model: "gpt-6.2-sol", In: 72_001, CacheRead: 200_000, Out: 10_000},  // long prompt: $0.288004 + $0.04 + $0.15
	}
	for _, c := range []struct {
		usage    []model.UsageInput
		unpriced int
	}{
		{answers, 0},
		{append(answers[:2:2], model.UsageInput{At: ti(3), Model: "codex-auto-review", Out: 50, Sidechain: true}), 1},
	} {
		r := newRig(t)
		r.at(t, 0, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
		r.saveUsage(t, &c.usage)
		u, err := usageForTask(r.ctx, r.tr, r.a.ID)
		require.NoError(t, err)
		assert.InDelta(t, 0.20+0.478004, u.USD, 1e-9)
		assert.Equal(t, c.unpriced, u.UnpricedAnswers)
	}
}

// usageForTask is UsageForTasks for one task.
func usageForTask(ctx context.Context, tr agentevent.UsageReader, id bson.ObjectID) (model.TaskUsage, error) {
	all, err := tr.UsageForTasks(ctx, []bson.ObjectID{id})
	return all[id], err
}

// The numbers of a task are the same whether it is read alone or with others.
func TestUsageForTasks_SameNumbersAsOneByOne(t *testing.T) {
	r := newRig(t)
	r.at(t, 0, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	r.at(t, 10, hook("PostToolUse", model.ToolClaimTask, "HERO-2"))
	r.at(t, 30, hook("SessionEnd", "", ""))
	r.saveUsage(t, &[]model.UsageInput{answerAt(2, "opus", 10), answerAt(15, "opus", 300), answerAt(40, "opus", 1000)})

	stranger := bson.NewObjectID()
	all, err := r.tr.UsageForTasks(r.ctx, []bson.ObjectID{r.a.ID, r.b.ID, stranger})
	require.NoError(t, err)
	require.Len(t, all, 2, "a task no session claimed is left out")
	for _, id := range []bson.ObjectID{r.a.ID, r.b.ID} {
		one, oneErr := usageForTask(r.ctx, r.tr, id)
		require.NoError(t, oneErr)
		assert.Equal(t, one, all[id])
	}
	covered, err := r.tr.CoverageForTasks(r.ctx, []bson.ObjectID{r.a.ID, r.b.ID, stranger})
	require.NoError(t, err)
	require.Len(t, covered, 2)
	for id := range covered {
		assert.Equal(t, model.TaskUsage{Sessions: all[id].Sessions, Unknown: all[id].Unknown, Uploads: all[id].Uploads, Idle: all[id].Idle}, covered[id])
	}
	assert.EqualValues(t, 10, all[r.a.ID].Models[0].Out)
	assert.EqualValues(t, 300, all[r.b.ID].Models[0].Out)
}
