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
	"iamhero.dev/pkg/utc"
)

func TestPush_RefreshesEveryTenantOfTheRepo(t *testing.T) {
	s := newSite(t, installs{"alice", "bob"}, "alice", "bob")
	s.refresh()
	require.Equal(t, []string{"old"}, s.tierOf("alice"))

	s.gh.push(shaB, "new")
	require.NoError(t, s.tiers.RepoPushed(context.Background(), "Acme/App", shaB))
	assert.Equal(t, shaB, s.row("bob").PushedSHA, "noted before the read, whatever the case of the name")
	s.refresh()
	for _, id := range []string{"alice", "bob"} {
		assert.Equal(t, []string{"new"}, s.tierOf(id), id)
		assert.Equal(t, shaB, s.row(id).HeadSHA, id)
		assert.Empty(t, s.row(id).PushedSHA, id)
	}
}

// Only a read that says something new wakes the open pages.
func TestRefresh_TellsThePagesWhatChanged(t *testing.T) {
	s := newSite(t, installs{"alice"}, "alice", "bob")
	s.refresh()
	assert.ElementsMatch(t, []string{"alice", "bob"}, s.told, "the first read, also a refused one")
	s.told = nil
	s.refresh()
	assert.Empty(t, s.told)
	s.gh.push(shaB, "new")
	s.refresh()
	assert.Equal(t, []string{"alice"}, s.told)
}

// What a request asks of the tiers, a day after the last read and with a push
// that was not read yet, is answered from the stored read.
func TestRequests_NeverAskGitHub(t *testing.T) {
	s := newSite(t, installs{"alice"}, "alice")
	ctx := tenant.Set(context.Background(), "alice")
	task := &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "alice", ProjectID: s.pid["alice"], Tier: &tasktier.Values{
		Predicted: "old", Actual: tasktier.Actual{State: tasktier.StateComplete, Names: []string{"old"}},
	}}
	require.NoError(t, s.tiers.SetGates(ctx, task.ProjectID, true))
	var names []string // what a list may be filtered by
	var reading []bson.ObjectID
	ask := func() (tasktier.TaskView, bool) {
		t.Helper()
		one, err := s.tiers.TaskView(ctx, task) // the task page, get_task
		require.NoError(t, err)
		list := tasktier.WithRenderMemo(ctx) // /today, /all
		many, err := s.tiers.TaskViews(list, []*taskmodel.Task{task, task})
		require.NoError(t, err)
		assert.Equal(t, one, many[1])
		names, reading, err = s.tiers.ProjectTierNames(list, []bson.ObjectID{task.ProjectID})
		require.NoError(t, err)
		_, person, err := s.tiers.CloseNeedsPerson(ctx, task) // the close gate
		require.NoError(t, err)
		_, _, err = s.tiers.RunNote(ctx, task)
		require.NoError(t, err)
		return one, person
	}

	v, person := ask()
	assert.True(t, v.Reading)
	assert.Empty(t, names)
	assert.Equal(t, []bson.ObjectID{task.ProjectID}, reading, "the list says that it waits for the file")
	assert.False(t, v.Effective.Known)
	assert.Empty(t, v.Effective.NotInSet, "there is no set yet")
	assert.True(t, person, "with the gates on an agent waits until the file was read")
	assert.Zero(t, s.gh.calls)

	s.refresh()
	s.stores.change(func(r *tasktier.RepoRead) { r.CheckedAt = utc.Now().Add(-24 * time.Hour) })
	s.gh.push(shaB, "new")
	require.NoError(t, s.tiers.RepoPushed(ctx, repo, shaB))
	before := s.gh.calls
	v, person = ask()
	assert.False(t, v.Reading)
	assert.Equal(t, []string{"old"}, names)
	assert.Empty(t, reading)
	assert.Equal(t, []string{"old"}, v.Names)
	assert.True(t, v.Effective.Known)
	assert.True(t, v.Behind)
	assert.True(t, person, "the push may have changed the rules")
	assert.Equal(t, before, s.gh.calls, "a request asked GitHub")
}

func TestRefresh_UnboundTenantGetsNoAccess(t *testing.T) {
	s := newSite(t, installs{"alice"}, "alice", "bob")
	s.refresh() // bob's refusal is no reason to repeat
	assert.Equal(t, []string{"old"}, s.tierOf("alice"))
	row := s.row("bob")
	assert.Equal(t, tasktier.ReadError, row.State)
	assert.Contains(t, row.Problem, "no access to this repo")
	assert.Nil(t, row.LastValid)
	assert.Empty(t, row.HeadSHA)
	assert.True(t, row.AnsweredAt.IsZero())

	active, err := s.tiers.Active(tenant.Set(context.Background(), "bob"), s.pid["bob"])
	require.NoError(t, err)
	assert.Equal(t, tasktier.SourceUnavailable, active.Source)
	assert.Empty(t, active.Set)
}

// A push while the file is read: the running workflow reads once more, and the
// row ends at the second push.
func TestPush_DuringARefreshIsReadAfterIt(t *testing.T) {
	s := newSite(t, installs{"alice"}, "alice")
	s.refresh()
	s.gh.push(shaB, "second")
	require.NoError(t, s.tiers.RepoPushed(context.Background(), repo, shaB))

	env := s.env()
	s.gh.onHead = func() {
		s.gh.push(shaC, "third")
		assert.NoError(t, s.tiers.RepoPushed(context.Background(), repo, shaC))
		env.SignalWorkflow("again", nil)
	}
	env.ExecuteWorkflow(tierrefresh.WorkflowName, repo)
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, shaC, s.row("alice").HeadSHA)
	assert.Equal(t, []string{"third"}, s.tierOf("alice"))
	assert.Empty(t, s.row("alice").PushedSHA)
}

// GitHub's API can be behind its own webhook. The push stays noted and the read
// is repeated until the pushed head shows, also when only an earlier one does.
func TestPush_GitHubShowsTheHeadLater(t *testing.T) {
	for name, first := range map[string]string{"the old head": shaA, "the head of an earlier push": shaB} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, installs{"alice"}, "alice")
			s.refresh()
			s.gh.push(first, "between")
			require.NoError(t, s.tiers.RepoPushed(context.Background(), repo, shaC))

			require.ErrorContains(t, s.activity.Refresh(context.Background(), repo), "does not show the pushed head")
			assert.Equal(t, first, s.row("alice").HeadSHA)
			assert.Equal(t, shaC, s.row("alice").PushedSHA, "still waited for")

			s.gh.onHead = func() { s.gh.push(shaC, "new") } // after the workflow's first read
			s.refresh()
			assert.Equal(t, shaC, s.row("alice").HeadSHA)
			assert.Equal(t, []string{"new"}, s.tierOf("alice"))
			assert.Empty(t, s.row("alice").PushedSHA)
		})
	}
}

func TestRefresh_GitHubFailureIsRetriedAndKeepsTheSet(t *testing.T) {
	for name, answer := range map[string]func(http.ResponseWriter){
		"rate limit": func(w http.ResponseWriter) {
			w.Header().Set("Retry-After", "1800")
			w.WriteHeader(http.StatusForbidden)
		},
		"server error": func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) },
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, installs{"alice"}, "alice")
			s.refresh()
			s.gh.push(shaB, "new")
			require.NoError(t, s.tiers.RepoPushed(context.Background(), repo, shaB))

			var tries int
			s.gh.refuse = func(w http.ResponseWriter) bool {
				if tries++; tries > 3 {
					return false
				}
				answer(w)
				return true
			}
			// One try by hand shows the state between the tries.
			require.Error(t, s.activity.Refresh(context.Background(), repo))
			row := s.row("alice")
			assert.Equal(t, tasktier.ReadError, row.State)
			assert.Equal(t, []string{"old"}, s.tierOf("alice"), "the last valid set stays")
			assert.Equal(t, shaB, row.PushedSHA, "the push is still to be read")
			assert.False(t, row.AnsweredAt.IsZero())
			active, err := s.tiers.Active(tenant.Set(context.Background(), "alice"), s.pid["alice"])
			require.NoError(t, err)
			assert.Equal(t, []string{"old"}, active.Set.Names())
			assert.Equal(t, 1, tries, "a request does not ask GitHub again right after a failure")

			env := s.env()
			from := env.Now()
			env.ExecuteWorkflow(tierrefresh.WorkflowName, repo)
			require.NoError(t, env.GetWorkflowError())
			waited := env.Now().Sub(from)
			if name == "rate limit" {
				assert.GreaterOrEqual(t, waited, time.Hour, "twice the time GitHub asked for")
			} else {
				assert.GreaterOrEqual(t, waited, 15*time.Second, "5 s, then 10 s")
			}
			assert.Equal(t, []string{"new"}, s.tierOf("alice"))
			assert.Empty(t, s.row("alice").PushedSHA)
		})
	}
}

// Every repo of a project is started once, also when no row exists yet.
func TestDaily_StartsEachRepoInUseOnce(t *testing.T) {
	s := newSite(t, installs{"alice", "bob"}, "alice", "bob")
	var started []string
	s.activity.Start = func(_ context.Context, r string) error { started = append(started, r); return nil }
	env := s.env()
	env.ExecuteWorkflow(tierrefresh.DailyWorkflowName)
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, []string{repo}, started)
}
