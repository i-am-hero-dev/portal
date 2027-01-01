//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// committingAgent commits in its folder on every message.
var committingAgent = strings.Replace(listeningAgent, `      printf '%s\n' "$line" | sed 's/"type":"user"/`,
	`      git -c user.email=a@example.com -c user.name=a commit -q --allow-empty -m "message" >> "$AGENT_LOG" 2>&1
      printf '%s\n' "$line" | sed 's/"type":"user"/`, 1)

// reviewStatus counts the moves of the task to review.
type reviewStatus struct{ moves atomic.Int32 }

func (s *reviewStatus) Update(_ context.Context, _ string, in *task.UpdateInput) (*taskmodel.Task, error) {
	if in.Status != nil && *in.Status == taskmodel.StatusReview {
		s.moves.Add(1)
	}
	return &taskmodel.Task{}, nil
}

// appOpens is GitHub for the hub's App: every pull request is number 7.
type appOpens struct{}

func (appOpens) RepoToken(context.Context, *ghinstall.Use, string, string) (string, time.Time, error) {
	return "planted", time.Time{}, nil
}

func (appOpens) ReadToken(context.Context, *ghinstall.Use, string, string) (string, time.Time, error) {
	return "planted", time.Time{}, nil
}

func (appOpens) OpenPR(_ context.Context, _, owner, name, _, _, _, _ string) (number int, url string, err error) {
	return 7, "https://github.com/" + owner + "/" + name + "/pull/7", nil
}

// A session in a copy of the repo, with the real keeper and hub services: the
// copy survives a lost agent, a new runner and a Retry; then its commits are
// in a pull request that auto-merge takes for a run's own, the task is in review
// and the copy is gone.
func TestHostedCopy_RetryThenDelivered(t *testing.T) {
	t.Parallel()
	remote := t.TempDir()
	github := filepath.Join(remote, "alice", "portal.git")
	require.NoError(t, os.MkdirAll(filepath.Dir(github), 0o700))
	run(t, remote, "clone", "-q", "--bare", gitRepo(t), github)
	status := &reviewStatus{}
	e := startSendEnv(t, committingAgent, true, func(e *sendEnv) {
		e.repo, e.github, e.status = "alice/portal", "file://"+remote+"/", status
		task := bson.NewObjectID()
		require.NoError(t, e.runs.Set(t.Context(), e.rn.TenantID, e.run.ID, bson.D{{Key: "repos", Value: []string{"alice/portal"}}, {Key: "pipeline", Value: model.SessionPipeline}, {Key: "taskID", Value: task}}))
		// The hub delivers only for a task that is open.
		_, err := e.db.Collection("tasks").InsertOne(t.Context(), bson.M{"_id": task, "tenantID": e.rn.TenantID, "status": taskmodel.StatusInProgress})
		require.NoError(t, err)
	})
	folder := filepath.Join(e.cfg.DataDir, "runs", "DEMO-1", "portal")
	require.Equal(t, folder, e.fresh().Folder)
	require.Equal(t, "message", run(t, folder, "log", "-1", "--format=%s"), e.log())

	e.stop()
	e.kill()
	e.open()
	eventually(t, func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second, 50*time.Millisecond)
	require.DirExists(t, folder)
	press := e.web("")
	require.NoError(t, e.cmds.RetryOnWeb(e.person(), press))
	e.executed(press.ID)
	e.finishes()

	require.NoDirExists(t, folder)
	got := e.fresh()
	require.Equal(t, []string{"hero/DEMO-1", "app:iamhero", ""}, []string{got.Deliveries[0].Branch, got.Deliveries[0].By, got.Deliveries[0].NeedsPR})
	prs, err := automerge.StorageRuns{Store: e.runs}.PRs(e.person(), got.TaskID)
	require.NoError(t, err)
	require.Equal(t, []automerge.RunPR{{Repo: "alice/portal", Number: 7, URL: "https://github.com/alice/portal/pull/7"}}, prs)
	require.True(t, got.HandedOver)
	require.EqualValues(t, 1, status.moves.Load())
	require.Equal(t, "3", run(t, github, "rev-list", "--count", "main..hero/DEMO-1"), "before the loss, after the Retry, and the last message")
}

// The hub closes the run while its agent works: the agent of the closed run is
// stopped before the next run of the task gets the folder.
func TestHostedCopy_ClosedRunIsStoppedForTheNext(t *testing.T) {
	t.Parallel()
	for name, restart := range map[string]bool{"same runner": false, "after a restart": true} {
		t.Run(name, func(t *testing.T) { closedRunIsStopped(t, restart) })
	}
}

func closedRunIsStopped(t *testing.T, restart bool) {
	t.Parallel()
	remote := t.TempDir()
	github := filepath.Join(remote, "alice", "portal.git")
	require.NoError(t, os.MkdirAll(filepath.Dir(github), 0o700))
	run(t, remote, "clone", "-q", "--bare", gitRepo(t), github)
	e := startSendEnv(t, committingAgent, true, func(e *sendEnv) {
		e.repo, e.github, e.beat = "alice/portal", "file://"+remote+"/", 200*time.Millisecond
	})
	require.NoError(t, e.runs.Set(t.Context(), e.rn.TenantID, e.run.ID, bson.D{{Key: "state", Value: model.RunFailed}, {Key: "live", Value: false}}))
	eventually(t, func() bool { return e.pool.active.Load() == 0 }, 20*time.Second, 50*time.Millisecond)
	if restart {
		e.stop()
		e.pool = e.open()
	}
	live, err := inspectKeeper(e.cfg.DataDir, e.run.ID.Hex())
	require.NoError(t, err)
	require.True(t, live, "its agent still runs")

	require.NoError(t, e.pool.evict(t.Context(), "DEMO-1", bson.NewObjectID().Hex()))
	live, err = inspectKeeper(e.cfg.DataDir, e.run.ID.Hex())
	require.NoError(t, err)
	require.False(t, live)
	folders, err := e.pool.ws.PrepareClones(t.Context(), "r2", "DEMO-1", []string{"alice/portal"})
	require.NoError(t, err)
	require.Equal(t, "message", run(t, folders.Main(), "log", "-1", "--format=%s"))
}
