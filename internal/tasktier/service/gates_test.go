package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/service"
	"iamhero.dev/pkg/actor"
)

func gatesOn(t *testing.T, repo string, predicted string) (tasks *memTasks, judge func(d tasktier.Diff) tasktier.Verdict) {
	t.Helper()
	svc, mt, task, _ := newValueSvc(t, repo)
	ctx := ctxAs(actor.TypeSystem)
	require.NoError(t, svc.SetGates(ctx, bson.NewObjectID(), true))
	if predicted != "" {
		task.Tier = nilValues(predicted)
	}
	return mt, func(d tasktier.Diff) tasktier.Verdict {
		v, err := svc.JudgeMerge(ctx, task, d)
		require.NoError(t, err)
		return v
	}
}

func nilValues(predicted string) *tasktier.Values { return &tasktier.Values{Predicted: predicted} }

// S4: with the switch off the judge does nothing and records nothing.
func TestJudgeMerge_GatesOffHoldsNothing(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	task.Tier = nilValues("contract") // would be held with gates on
	v, err := svc.JudgeMerge(ctxAs(actor.TypeSystem), task, tasksDiff("db/migrations/1.sql"))
	require.NoError(t, err)
	assert.False(t, v.GatesOn)
	assert.Empty(t, v.Hold)
	assert.Empty(t, tasks.changes)
}

func tasksDiff(files ...string) tasktier.Diff {
	return tasktier.Diff{Files: files, SHAs: []string{"abc1234"}}
}

// S1: a migration in the diff makes the actual tier contract, which does not
// allow auto-merge, although the task was predicted fix.
func TestJudgeMerge_MigrationHeldAsContract(t *testing.T) {
	tasks, judge := gatesOn(t, "o/r", "fix")
	v := judge(tasksDiff("db/migrations/0042.sql", "a.go"))
	assert.True(t, v.GatesOn)
	assert.Contains(t, v.Hold, "contract")
	assert.Contains(t, v.Hold, "db/migrations/0042.sql is tier contract")
	require.Len(t, tasks.changes, 1)
	assert.Equal(t, tasktier.StateComplete, tasks.changes[0].State)
	assert.Equal(t, []string{"contract"}, tasks.changes[0].Names)
}

func TestJudgeMerge_TemplOnlyUsesPredictedAndMerges(t *testing.T) {
	tasks, judge := gatesOn(t, "o/r", "fix")
	v := judge(tasksDiff("internal/x/view.templ"))
	assert.True(t, v.GatesOn)
	assert.Empty(t, v.Hold)
	require.Len(t, tasks.changes, 1)
	assert.Empty(t, tasks.changes[0].Names, "complete with the empty set")
}

// S8: a diff that could not be read holds the merge and says so.
func TestJudgeMerge_UnavailableHolds(t *testing.T) {
	tasks, judge := gatesOn(t, "o/r", "fix")
	v := judge(tasktier.Diff{Unavailable: "the PR's changed files could not all be listed"})
	assert.Contains(t, v.Hold, "actual tier is unavailable")
	assert.Contains(t, v.Hold, "could not all be listed")
	require.Len(t, tasks.changes, 1)
	assert.Equal(t, tasktier.StateUnavailable, tasks.changes[0].State)
}

func TestJudgeMerge_NoTierHolds(t *testing.T) {
	_, judge := gatesOn(t, "o/r", "")
	assert.Contains(t, judge(tasksDiff("a.go")).Hold, "has no tier")
}

func TestJudgeMerge_SplitTierHolds(t *testing.T) {
	_, judge := gatesOn(t, "o/r", "multi")
	assert.Contains(t, judge(tasksDiff("a.go")).Hold, "must be split")
}

func TestJudgeMerge_NoRepoNothingHeld(t *testing.T) {
	_, judge := gatesOn(t, "", "contract")
	v := judge(tasksDiff("db/migrations/1.sql"))
	assert.False(t, v.GatesOn)
}

// The same head judged again (another check run) adds no history line; a new
// head does.
func TestJudgeMerge_RepeatedHeadRecordedOnce(t *testing.T) {
	tasks, judge := gatesOn(t, "o/r", "fix")
	judge(tasksDiff("a.go"))
	judge(tasksDiff("a.go"))
	assert.Len(t, tasks.changes, 1)
	d := tasksDiff("a.go")
	d.SHAs = []string{"def5678"}
	judge(d)
	assert.Len(t, tasks.changes, 2)
}

func TestCloseNeedsPerson(t *testing.T) {
	svc, _, task, _ := newValueSvc(t, "o/r")
	ctx := ctxAs(actor.TypeUser)
	task.Tier = &tasktier.Values{Owner: "contract"}
	_, needed, err := svc.CloseNeedsPerson(ctx, task)
	require.NoError(t, err)
	assert.False(t, needed, "gates off")

	require.NoError(t, svc.SetGates(ctx, task.ProjectID, true))
	names, needed, err := svc.CloseNeedsPerson(ctx, task)
	require.NoError(t, err)
	assert.True(t, needed)
	assert.Equal(t, []string{"contract"}, names)

	task.Tier = &tasktier.Values{Owner: "fix"}
	_, needed, _ = svc.CloseNeedsPerson(ctx, task)
	assert.False(t, needed)

	task.Tier = &tasktier.Values{} // unknown tier: closing is not locked
	_, needed, _ = svc.CloseNeedsPerson(ctx, task)
	assert.False(t, needed)
}

// handOver marks the task pending the way a move to review does: the service
// stages the mark on the task and the task storage stores it with the status
// (here the fake store takes it).
func handOver(t *testing.T, svc *service.Service, tasks *memTasks, task *model.Task, gen string) {
	t.Helper()
	require.NoError(t, svc.StagePending(ctxAs(actor.TypeSystem), task, gen))
	require.NotNil(t, task.PendingTier)
	require.NoError(t, tasks.ApplyTier(context.Background(), task.ID, &task.PendingTier.Change, &task.PendingTier.Actual))
	task.PendingTier = nil
}

func TestRecordDiff_NoCodeIsNotApplicable(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	handOver(t, svc, tasks, task, "g1")
	ok, err := svc.RecordDiff(ctxAs(actor.TypeSystem), task, "g1", tasktier.Diff{NoCode: true}, "moved to review")
	require.NoError(t, err)
	assert.True(t, ok)
	require.Len(t, tasks.changes, 2)
	assert.Equal(t, tasktier.StateNotApplicable, tasks.changes[1].State)
}

// A manual task whose commits touch only .templ files is recorded as complete
// with the empty set; the hand-over's pending entry comes first.
func TestRecordDiff_TemplOnlyIsCompleteEmpty(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	handOver(t, svc, tasks, task, "g1")
	ok, err := svc.RecordDiff(ctxAs(actor.TypeSystem), task, "g1", tasksDiff("internal/a/x.templ", "internal/a/y.templ"), "moved to review")
	require.NoError(t, err)
	assert.True(t, ok)
	require.Len(t, tasks.changes, 2)
	assert.Equal(t, tasktier.StatePending, tasks.changes[0].State)
	assert.Equal(t, tasktier.StateComplete, tasks.changes[1].State)
	assert.Empty(t, tasks.changes[1].Names)
	assert.Equal(t, "moved to review", tasks.changes[1].Reason)
}

// The same read twice adds one entry; a read of an older hand-over is dropped.
func TestRecordDiff_OnceAndOnlyForTheCurrentHandOver(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	ctx := ctxAs(actor.TypeSystem)
	handOver(t, svc, tasks, task, "g1")
	handOver(t, svc, tasks, task, "g2") // sent back and handed over again before g1's read finished
	ok, err := svc.RecordDiff(ctx, task, "g1", tasksDiff("a.go"), "late")
	require.NoError(t, err)
	assert.False(t, ok, "the older read is dropped")
	ok, _ = svc.RecordDiff(ctx, task, "g2", tasksDiff("a.go"), "r")
	assert.True(t, ok)
	ok, _ = svc.RecordDiff(ctx, task, "g2", tasksDiff("a.go"), "retry")
	assert.False(t, ok, "a retry writes nothing")
	assert.Len(t, tasks.changes, 3, "pending g1, pending g2, complete g2")
}

// A repo file that was never valid sorts nothing: the answer is unavailable,
// never "complete, no special paths".
func TestRecordDiff_NoValidSetIsUnavailable(t *testing.T) {
	svc, tasks, task, sets := newValueSvc(t, "o/r")
	sets.user = &tasktier.UserRow{} // an empty set in force
	handOver(t, svc, tasks, task, "g1")
	ok, err := svc.RecordDiff(ctxAs(actor.TypeSystem), task, "g1", tasksDiff("db/migrations/1.sql"), "r")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, tasktier.StateUnavailable, tasks.changes[len(tasks.changes)-1].State)
}

// While a hand-over's diff is not judged, an agent cannot close the task; the
// owner's own tier is a decision and lifts that; a task never handed over is
// not locked by an unknown tier; with the switch off nothing is locked.
func TestCloseNeedsPerson_WhileTheDiffIsNotJudged(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	ctx := ctxAs(actor.TypeUser)
	require.NoError(t, svc.SetGates(ctx, task.ProjectID, true))

	_, needed, _ := svc.CloseNeedsPerson(ctx, task)
	assert.False(t, needed, "never handed over")

	handOver(t, svc, tasks, task, "g1")
	names, needed, err := svc.CloseNeedsPerson(ctx, task)
	require.NoError(t, err)
	assert.True(t, needed)
	assert.Empty(t, names, "locked because the tier is not known yet, not for a tier")

	_, err = svc.RecordDiff(ctxAs(actor.TypeSystem), task, "g1", tasksDiff("a.go"), "r")
	require.NoError(t, err)
	_, needed, _ = svc.CloseNeedsPerson(ctx, task)
	assert.False(t, needed, "no path tier, no prediction: known empty, closing as before")

	handOver(t, svc, tasks, task, "g2")
	task.Tier.Owner = "fix"
	_, needed, _ = svc.CloseNeedsPerson(ctx, task)
	assert.False(t, needed, "the owner's tier is a decision")
	task.Tier.Owner = ""

	require.NoError(t, svc.SetGates(ctx, task.ProjectID, false))
	_, needed, _ = svc.CloseNeedsPerson(ctx, task)
	assert.False(t, needed, "switch off")
}

// The switch is read before anything else: with it off a failing read of the
// tier sets does not reach a merge or a close.
func TestGatesOff_NeverReadsTheSets(t *testing.T) {
	svc, _, task, sets := newValueSvc(t, "o/r")
	sets.failUser = true
	on, err := svc.GatesOn(ctxAs(actor.TypeSystem), task)
	require.NoError(t, err)
	assert.False(t, on)
	v, err := svc.JudgeMerge(ctxAs(actor.TypeSystem), task, tasksDiff("a.go"))
	require.NoError(t, err)
	assert.False(t, v.GatesOn)
	_, needed, err := svc.CloseNeedsPerson(ctxAs(actor.TypeSystem), task)
	require.NoError(t, err)
	assert.False(t, needed)
}

// While a hand-over's read is pending, a pre-merge judgement never touches the
// actual (it would replace the pending mark with the PR alone), and it does
// not overwrite a finished read either, in either order.
func TestJudgeMerge_NeverReplacesAHandOversActual(t *testing.T) {
	svc, mem, task, sets := newValueSvc(t, "o/r")
	sets.gates = true
	ctx := ctxAs(actor.TypeSystem)
	handOver(t, svc, mem, task, "g1")
	n := len(mem.changes)

	v, err := svc.JudgeMerge(ctx, task, tasksDiff("v.templ")) // the PR alone looks harmless
	require.NoError(t, err)
	assert.True(t, v.GatesOn)
	assert.Len(t, mem.changes, n, "pending stays as it is")
	assert.Equal(t, tasktier.StatePending, task.Tier.Actual.State)
	_, needed, _ := svc.CloseNeedsPerson(ctx, task)
	assert.True(t, needed, "an agent still cannot close it")

	ok, err := svc.RecordDiff(ctx, task, "g1", tasksDiff("v.templ", "db/migrations/1.sql"), "r")
	require.NoError(t, err)
	assert.True(t, ok, "the read of the hand-over still lands")

	n = len(mem.changes)
	_, err = svc.JudgeMerge(ctx, task, tasksDiff("v.templ"))
	require.NoError(t, err)
	assert.Len(t, mem.changes, n, "a finished read is not overwritten by one PR")
}

// Before the first read of the repo's tier file a diff cannot be sorted. That
// passes, so nothing is recorded; what no set could change is recorded at once.
func TestDiff_WaitsForTheTierFile(t *testing.T) {
	sets, tasks := newMemSets(t), newMemTasks(t, tasktier.Actual{State: tasktier.StatePending, Gen: "g1"})
	svc, err := service.New(service.Config{Sets: sets, Reads: noReads(t), RepoFiles: true, Repos: repoName(t, "o/r"), Tasks: tasks, Logger: zap.NewNop()})
	require.NoError(t, err)
	ctx := ctxAs(actor.TypeSystem)
	task := &model.Task{ID: bson.NewObjectID(), TenantID: "u1", ProjectID: bson.NewObjectID()}
	require.NoError(t, svc.SetGates(ctx, task.ProjectID, true))

	_, err = svc.RecordDiff(ctx, task, "g1", tasksDiff("a.go"), "handed over")
	require.ErrorIs(t, err, tasktier.ErrFileNotRead)
	v, err := svc.JudgeMerge(ctx, task, tasksDiff("a.go"))
	require.NoError(t, err)
	assert.NotEmpty(t, v.Wait)
	assert.Empty(t, tasks.changes)

	done, err := svc.RecordDiff(ctx, task, "g1", tasktier.Diff{Unavailable: "no access"}, "handed over")
	require.NoError(t, err)
	assert.True(t, done)
	assert.Equal(t, tasktier.StateUnavailable, tasks.actual.State)
}
