//go:build integration

package mcpserver_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	agentmodel "iamhero.dev/internal/agentevent/model"
	eventstore "iamhero.dev/internal/agentevent/storage"
	deliverymodel "iamhero.dev/internal/delivery/model"
	deliverystore "iamhero.dev/internal/delivery/storage"
	runnermodel "iamhero.dev/internal/runner/model"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstorage "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/tasktier"
	tiersvc "iamhero.dev/internal/tasktier/service"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/internal/tierdiff"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// fakeFlow starts no Temporal workflow: it keeps the input the hub would have
// started, so the test runs the read itself, when it chooses.
type fakeFlow struct {
	client.Client
	started []tierdiff.Input
}

//nolint:gocritic // the client.Client interface fixes this signature
func (f *fakeFlow) ExecuteWorkflow(_ context.Context, _ client.StartWorkflowOptions, _ any, args ...any) (client.WorkflowRun, error) {
	f.started = append(f.started, args[0].(tierdiff.Input))
	return nil, nil
}

// commitsGitHub is a GitHub whose commits touch the files the test says.
type commitsGitHub struct{ files map[string][]string }

func (g commitsGitHub) Open(context.Context, string, string) (tierdiff.Repo, error) { return g, nil }
func (g commitsGitHub) Pull(context.Context, int) (tierdiff.Pull, error) {
	return tierdiff.Pull{}, nil
}

func (g commitsGitHub) Commit(_ context.Context, sha string) (tierdiff.Commit, error) {
	return tierdiff.Commit{Files: g.files[sha], Full: true}, nil
}

type noRuns struct{}

func (noRuns) PRs(context.Context, bson.ObjectID) ([]tierdiff.RunPR, error) { return nil, nil }

type storedTasks struct{ s *taskstorage.MongoStorage }

func (t storedTasks) Get(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
	return t.s.FindByID(ctx, id)
}

type tierWorld struct {
	f       *fixture
	tiers   *tiersvc.Service
	flow    *fakeFlow
	act     *tierdiff.Activity
	store   *taskstorage.MongoStorage
	records *deliverystore.Mongo
}

// newTierWorld wires the tier gates over the fixture the way the hub does:
// close gate and review hook on the task service, gates on for the Work
// project, a default repo so its tasks have a tier, and a read whose GitHub is
// a fake that lists the files each commit touched.
func newTierWorld(t *testing.T, files map[string][]string) *tierWorld {
	t.Helper()
	f := setup(t)
	log := zap.NewNop()
	tiers, err := tierwire.Build(f.owner, f.ses, nil, log)
	require.NoError(t, err)
	flow := &fakeFlow{}
	svc, ok := f.tasks.(*tasksvc.TaskService)
	require.True(t, ok)
	svc.SetCloseGate(tiers)
	svc.SetReviewHook(tierdiff.NewStarter(flow, "q", tiers))

	pid, err := bson.ObjectIDFromHex(f.workProjectID)
	require.NoError(t, err)
	require.NoError(t, tiers.SetGates(f.owner, pid, true))
	require.NoError(t, runnerstore.NewDefaultStorage(f.ses).Put(f.owner, &runnermodel.RunDefault{TenantID: "u1", ProjectID: pid, ProjectKey: f.workProjectKey, DefaultRepo: "o/r"}))

	// The default repo counts only while it is a confirmed repo of the project.
	require.NoError(t, eventstore.NewMongoStorage(f.ses).InsertRoute(f.owner, &agentmodel.Route{
		ProjectID: pid, ProjectKey: f.workProjectKey, Kind: agentmodel.RouteGitRemote, Pattern: "github.com/o/r",
	}))

	store := taskstorage.NewMongoStorage(f.ses, log)
	records := deliverystore.New(f.ses)
	return &tierWorld{
		f: f, tiers: tiers, flow: flow, store: store, records: records,
		act: &tierdiff.Activity{GitHub: commitsGitHub{files}, Tasks: storedTasks{store}, Runs: noRuns{}, Records: records, Tiers: tiers, Log: log},
	}
}

// task creates a task as the agent through MCP and returns its key and id.
func (w *tierWorld) task(t *testing.T, title string) (key string, id bson.ObjectID) {
	t.Helper()
	text, isErr := w.f.call(t, "create_task", map[string]any{"project_key": w.f.workProjectKey, "title": title})
	require.False(t, isErr, text)
	var out struct {
		Task struct {
			Key string `json:"key"`
			ID  string `json:"id"`
		} `json:"task"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &out))
	oid, err := bson.ObjectIDFromHex(out.Task.ID)
	require.NoError(t, err)
	return out.Task.Key, oid
}

// link records a commit of the task in repo o/r, like a push webhook would.
func (w *tierWorld) link(t *testing.T, key string, id bson.ObjectID, sha string) {
	t.Helper()
	pid, _ := bson.ObjectIDFromHex(w.f.workProjectID)
	require.NoError(t, w.records.Save(w.f.owner, &deliverymodel.Delivery{
		TenantID: "u1", TaskID: id, TaskKey: key, ProjectID: pid,
		Commits: []deliverymodel.Commit{{Repo: "o/r", SHA: sha, At: utc.Now()}},
	}))
}

func (w *tierWorld) fetch(t *testing.T, id bson.ObjectID) *taskmodel.Task {
	t.Helper()
	got, err := w.store.FindByID(w.f.owner, id)
	require.NoError(t, err)
	return got
}

func (w *tierWorld) toReview(t *testing.T, key string) {
	t.Helper()
	for _, st := range []string{"in_progress", "review"} {
		text, isErr := w.f.call(t, "update_task", map[string]any{keyArg: key, "status": st})
		require.False(t, isErr, text)
	}
}

const (
	shaTempl = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	shaMig   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// S9 end to end: a manual task whose linked commit touches only .templ files
// is marked pending the moment it moves to review (an agent cannot close it
// then), the read completes it with the empty set, and the history has both
// entries.
func TestTierHandOver_ManualTemplOnlyEndsCompleteEmpty(t *testing.T) {
	w := newTierWorld(t, map[string][]string{shaTempl: {"internal/x/view.templ"}})
	key, id := w.task(t, "templ only")
	w.link(t, key, id, shaTempl)
	w.toReview(t, key)

	got := w.fetch(t, id)
	require.NotNil(t, got.Tier)
	assert.Equal(t, tasktier.StatePending, got.Tier.Actual.State, "marked in the same step as the move")
	require.Len(t, w.flow.started, 1)
	assert.Equal(t, got.Tier.Actual.Gen, w.flow.started[0].Gen)

	text, isErr := w.f.call(t, "update_task", map[string]any{keyArg: key, "status": "done"})
	require.True(t, isErr)
	assert.Contains(t, text, "not known yet", "an agent cannot close it while the read is pending")
	assert.Equal(t, taskmodel.StatusReview, w.fetch(t, id).Status)

	require.NoError(t, w.act.Run(w.f.owner, w.flow.started[0]))
	require.NoError(t, w.act.Run(w.f.owner, w.flow.started[0]), "a retry adds nothing")

	got = w.fetch(t, id)
	assert.Equal(t, tasktier.StateComplete, got.Tier.Actual.State)
	assert.Empty(t, got.Tier.Actual.Names)
	require.Len(t, got.Tier.History, 2, "pending, then complete")
	assert.Equal(t, tasktier.StatePending, got.Tier.History[0].State)
	assert.Equal(t, tasktier.StateComplete, got.Tier.History[1].State)
}

// S5 end to end: a task whose commit touches a migration ends with tier
// contract (person_check): the agent's done is refused through MCP, the status
// stays, and the owner can close it.
func TestTierHandOver_MigrationNeedsAPersonToClose(t *testing.T) {
	w := newTierWorld(t, map[string][]string{shaMig: {"db/migrations/0042.sql"}})
	key, id := w.task(t, "migration")
	w.link(t, key, id, shaMig)
	w.toReview(t, key)
	require.NoError(t, w.act.Run(w.f.owner, w.flow.started[0]))
	assert.Equal(t, []string{"contract"}, w.fetch(t, id).Tier.Actual.Names)

	text, isErr := w.f.call(t, "update_task", map[string]any{keyArg: key, "status": "done"})
	require.True(t, isErr)
	assert.Contains(t, text, "contract")
	assert.Equal(t, taskmodel.StatusReview, w.fetch(t, id).Status, "nothing was stored")

	done := taskmodel.StatusDone
	_, err := w.f.tasks.Update(w.f.owner, id.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err, "the owner closes it")
	assert.Equal(t, taskmodel.StatusDone, w.fetch(t, id).Status)
}

// S7 end to end: a parent whose tier asks for a person stays open after its
// last subtask closes, and the owner closes it afterwards.
func TestTierParent_WaitsForAPersonThenTheOwnerCloses(t *testing.T) {
	w := newTierWorld(t, nil)
	parentKey, parentID := w.task(t, "parent")
	text, isErr := w.f.call(t, "create_task", map[string]any{"project_key": w.f.workProjectKey, "title": "child", "parent_key": parentKey})
	require.False(t, isErr, text)
	var out struct {
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &out))
	childID, err := bson.ObjectIDFromHex(out.Task.ID)
	require.NoError(t, err)

	ownerCtx := actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "u1", Type: actor.TypeUser, Name: "owner"})
	require.NoError(t, w.tiers.SetOwner(ownerCtx, w.fetch(t, parentID), "contract", "migration planned"))

	walk := func(id bson.ObjectID, steps ...string) {
		for _, st := range steps {
			_, werr := w.f.tasks.Update(w.f.owner, id.Hex(), &task.UpdateInput{Status: &st})
			require.NoError(t, werr, st)
		}
	}
	walk(parentID, taskmodel.StatusInProgress, taskmodel.StatusReview)
	walk(childID, taskmodel.StatusInProgress, taskmodel.StatusReview, taskmodel.StatusDone)
	assert.Equal(t, taskmodel.StatusReview, w.fetch(t, parentID).Status, "the parent waits for a person")

	walk(parentID, taskmodel.StatusDone) // the owner closes the parent

	assert.Equal(t, taskmodel.StatusDone, w.fetch(t, parentID).Status)
}
