//go:build integration

package tierrefresh_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tierrefresh"
	"iamhero.dev/pkg/tenant"
)

// gated is a site whose project has read the tier "old"; its task has a diff
// that no tier's paths match, so the predicted tier decides.
type gated struct {
	*site
	ctx   context.Context
	task  *taskmodel.Task
	wakes int
}

func newGated(t *testing.T, gates bool) *gated {
	t.Helper()
	s := newSite(t, installs{"alice"}, "alice")
	g := &gated{site: s, ctx: tenant.Set(context.Background(), "alice")}
	g.task = &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "alice", ProjectID: s.pid["alice"], Tier: &tasktier.Values{
		Predicted: "old", Actual: tasktier.Actual{State: tasktier.StateComplete, Names: []string{"old"}, Gen: "g1"},
	}}
	require.NoError(t, s.tiers.SetGates(g.ctx, g.task.ProjectID, gates))
	s.activity.Wake = func(_ context.Context, uses []tasktier.RepoUse) error {
		g.wakes += len(uses)
		return nil
	}
	s.gh.push(shaA, "old\n    automerge: true")
	s.refresh()
	g.wakes = 0
	return g
}

func (g *gated) push(tier string) {
	g.t.Helper()
	g.gh.push(shaB, tier)
	require.NoError(g.t, g.tiers.RepoPushed(g.ctx, repo, shaB))
}

// judge asks both gates and checks that neither asked GitHub.
func (g *gated) judge() (merge tasktier.Verdict, person bool) {
	g.t.Helper()
	before := g.gh.calls
	merge, err := g.tiers.JudgeMerge(g.ctx, g.task, tasktier.Diff{Files: []string{"a.go"}, SHAs: []string{shaC}})
	require.NoError(g.t, err)
	_, person, err = g.tiers.CloseNeedsPerson(g.ctx, g.task)
	require.NoError(g.t, err)
	assert.Equal(g.t, before, g.gh.calls, "a gate asked GitHub")
	return merge, person
}

func TestGates_WaitForAPushAndDecideOnTheNewSet(t *testing.T) {
	g := newGated(t, true)
	merge, person := g.judge()
	assert.Equal(t, tasktier.Verdict{GatesOn: true}, merge, "read: the PR may merge")
	assert.False(t, person)

	g.push("old\n    person_check: true")
	merge, person = g.judge()
	assert.Contains(t, merge.Wait, tasktier.FileWaitPrefix)
	assert.False(t, merge.Overdue, "a push of this second is no news for a person")
	assert.Empty(t, merge.Hold)
	assert.True(t, person)
	v, err := g.tiers.TaskView(g.ctx, g.task)
	require.NoError(t, err)
	assert.True(t, v.Behind)
	done := *g.task
	done.Status = taskmodel.StatusDone
	v, err = g.tiers.TaskView(g.ctx, &done)
	require.NoError(t, err)
	assert.False(t, v.Behind, "nothing waits on a closed task")

	g.refresh()
	assert.Equal(t, 1, g.wakes, "the waiting PRs are judged again")
	merge, person = g.judge()
	assert.Empty(t, merge.Wait)
	assert.Contains(t, merge.Hold, "old", "the new file does not allow auto-merge")
	assert.True(t, person, "the new file asks for a person")
}

// A push that did not touch the tier file ends the wait too.
func TestGates_GoOnWhenThePushChangedNothing(t *testing.T) {
	g := newGated(t, true)
	g.told = nil
	g.push("old\n    automerge: true")
	g.refresh()
	assert.Equal(t, 1, g.wakes)
	assert.Equal(t, []string{"alice"}, g.told, "open pages drop the mark")
	merge, person := g.judge()
	assert.Equal(t, tasktier.Verdict{GatesOn: true}, merge)
	assert.False(t, person)
}

func TestGates_StayPendingWhenTheRefreshFails(t *testing.T) {
	g := newGated(t, true)
	g.push("old\n    automerge: true")
	g.gh.refuse = func(w http.ResponseWriter) bool {
		w.WriteHeader(http.StatusInternalServerError)
		return true
	}
	env := g.env()
	env.ExecuteWorkflow(tierrefresh.WorkflowName, repo)
	require.Error(t, env.GetWorkflowError(), "all tries are used up")
	assert.Positive(t, g.wakes, "the waiting PR gets to say why it waits")
	at := g.row("alice").PushedAt.Add(-time.Hour)
	g.stores.change(func(r *tasktier.RepoRead) { r.PushedAt = at })
	merge, person := g.judge()
	assert.Contains(t, merge.Wait, "the push is not read yet")
	assert.True(t, merge.Overdue)
	assert.True(t, person, "an agent cannot close; the owner is never asked")

	g.gh.refuse = nil
	g.refresh() // the daily one, or the next push
	merge, person = g.judge()
	assert.Equal(t, tasktier.Verdict{GatesOn: true}, merge)
	assert.False(t, person)
}

// A repo that the App lost keeps the wait: the old rules must not come back.
func TestGates_StayPendingWhenGitHubRefuses(t *testing.T) {
	g := newGated(t, true)
	g.push("old\n    person_check: true")
	g.gh.refuse = func(w http.ResponseWriter) bool {
		w.WriteHeader(http.StatusNotFound)
		return true
	}
	g.refresh() // no retry helps, so it ends without an error
	assert.Equal(t, tasktier.ReadError, g.row("alice").State)
	merge, person := g.judge()
	assert.Contains(t, merge.Wait, tasktier.FileWaitPrefix)
	assert.True(t, person)
}

// The diff of a hand-over is sorted by the new paths, not by those before the
// push.
func TestGates_HandOverDiffWaits(t *testing.T) {
	g := newGated(t, true)
	g.push("old\n    automerge: true")
	_, err := g.tiers.RecordDiff(g.ctx, g.task, "g1", tasktier.Diff{Files: []string{"a.go"}, SHAs: []string{shaC}}, "handed over")
	require.ErrorIs(t, err, tasktier.ErrFileNotRead)
	require.NoError(t, g.tiers.SetGates(g.ctx, g.task.ProjectID, false))
	_, err = g.tiers.RecordDiff(g.ctx, g.task, "g1", tasktier.Diff{Files: []string{"a.go"}, SHAs: []string{shaC}}, "handed over")
	require.NotErrorIs(t, err, tasktier.ErrFileNotRead)
}

func TestGates_OffWaitForNothing(t *testing.T) {
	g := newGated(t, false)
	g.push("new")
	merge, person := g.judge()
	assert.Equal(t, tasktier.Verdict{}, merge)
	assert.False(t, person)
	v, err := g.tiers.TaskView(g.ctx, g.task)
	require.NoError(t, err)
	assert.False(t, v.Behind)
}
