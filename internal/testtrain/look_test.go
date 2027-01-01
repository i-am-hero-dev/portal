package testtrain_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/internal/testtrain/mocks"
	"iamhero.dev/pkg/errx"
)

func TestLook_TheReviewWaitsForTheLast(t *testing.T) {
	s := handedOver(t)
	waits, runs := s.job(browser, testtrain.Waiting), s.job(browser, testtrain.Running)
	green, last := s.job(integration, testtrain.Passed), s.job(browser, testtrain.Passed)
	s.reads(s.plan(), waits, s.job(integration, testtrain.Waiting))
	s.readsPlan(s.plan())
	assert.Equal(t, testtrain.Working, s.look())

	s.reads(s.plan(), runs, green)
	s.hears(green)
	assert.Equal(t, testtrain.Working, s.look())
	assert.Empty(t, s.started)

	s.reads(s.plan(green), last, green)
	s.hears(last)
	s.readsPlan(s.plan(green, last))
	assert.Equal(t, testtrain.Over, s.look())
	assert.Equal(t, []string{shaA}, s.started)
	require.Len(t, s.comments, 2)
	assert.Contains(t, s.comments[0].text, "**Tests integration passed** at `a1a1a1a1`, 1m30s on `mac`")
	assert.Zero(t, s.moves)
}

func TestLook_AFailureNamesTheTests(t *testing.T) {
	s := handedOver(t)
	red, green := s.failed(), s.job(integration, testtrain.Passed)
	s.reads(s.plan(), red, s.job(integration, testtrain.Waiting))
	s.hears(red)
	s.asksToMove(s.plan(red), true)
	assert.Equal(t, testtrain.Working, s.look(), "the other job still runs")
	assert.Equal(t, taskmodel.StatusInProgress, s.task.Status, "the author does not wait for it")
	once := testtrain.OnceID(taskID, red.ID)
	require.Len(t, s.told, 1)
	assert.Contains(t, s.told[once], "DEMO-1: the browser tests of a1a1a1a1 failed")
	require.Len(t, s.comments, 1)
	for _, want := range []string{
		"**Tests browser failed** at `a1a1a1a1`", "`[chromium] › tasks.spec.ts:12:5 › tasks › adds a task`", "toBeVisible() failed",
		"`[chromium] › inbox.spec.ts:7:5 › inbox › is empty`", "https://hero.example/test-jobs/" + red.ID.Hex(),
	} {
		assert.Contains(t, s.comments[0].text, want)
	}

	s.reads(s.plan(red), red, green)
	s.hears(green)
	s.readsPlan(s.plan(red, green))
	assert.Equal(t, testtrain.Over, s.look())
	assert.Equal(t, 1, s.moves)
	assert.Len(t, s.comments, 2)
	assert.Len(t, s.told, 1, "once: a second message has the same id")
	assert.Empty(t, s.started)
}

func TestLook_ALateResultOfAnOlderCommit(t *testing.T) {
	s := handedOver(t)
	s.train.Stale = true
	p := s.plan()
	s.readsPlan(p)
	s.next(s.jobs.EXPECT().Leave(mock.Anything, p).Return(nil).Call)
	assert.Equal(t, testtrain.Over, s.look())
	assert.Empty(t, s.comments)
	assert.Zero(t, s.moves)
}

func TestLook_NobodyCouldRunIt(t *testing.T) {
	s := handedOver(t)
	s.noTaker = testtrain.NobodyTakes
	var waits, broken []testtrain.Job
	for _, k := range []string{browser, integration} {
		j := s.job(k, testtrain.Waiting)
		waits = append(waits, j)
		over := s.job(k, testtrain.Broken)
		over.ID, over.Reason = j.ID, s.noTaker
		broken = append(broken, over)
	}
	s.readsPlan(s.plan())
	s.readsJobs(waits...)
	for i := range waits {
		s.next(s.jobs.EXPECT().GiveUp(mock.Anything, &waits[i], s.noTaker, mock.Anything).Return(nil).Call)
	}
	s.next(s.jobs.EXPECT().Of(mock.Anything, "acme", shop, shaA).Return(broken, nil).Call)
	s.readsTask()
	s.hears(broken...)
	assert.Equal(t, testtrain.Over, s.look())
	require.Len(t, s.comments, 2)
	assert.Contains(t, s.comments[0].text, "could not run")
	assert.Contains(t, s.comments[0].text, "testJobs")
	assert.Zero(t, s.moves)
	assert.Empty(t, s.started)

	d := newDesk(t)
	d.readsPlan(s.plan(broken...))
	d.readsRepo(shaA, true, "internal/views/page.templ")
	d.readsJobs(shaA, broken...)
	d.stores(nil)
	d.adds(shaA, "browser 1", "integration 1")
	d.readsJobs(shaA, broken...)
	d.leaves()
	d.plan(asks(shaA))

	s.noTaker, s.train = "", d.stored[0]
	s.handOver = s.train.HandOver
	again := s.plan(broken...)
	s.reads(again, append(broken, s.job(browser, testtrain.Waiting), s.job(integration, testtrain.Waiting))...)
	s.readsPlan(again)
	assert.Equal(t, testtrain.Working, s.look())
	assert.Len(t, s.comments, 2)
}

// The fix of a task that nobody handed over yet fails too: its author hears it.
func TestLook_AFailureOutsideReview(t *testing.T) {
	s := newScene(t, shaB, kinds()[1])
	s.task.Status = taskmodel.StatusInProgress
	red := s.job(integration, testtrain.Failed)
	red.Log = "--- FAIL: TestPrice (0s)"
	s.reads(s.plan(), red)
	s.hears(red)
	s.readsPlan(s.plan(red))
	assert.Equal(t, testtrain.Over, s.look())
	s.reads(s.plan(red), red)
	s.readsPlan(s.plan(red))
	s.readsPlan(s.plan(red))
	assert.Equal(t, testtrain.Over, s.look())
	assert.Zero(t, s.moves)
	assert.Len(t, s.told, 1)
}

func TestLook_NothingLeftToFollow(t *testing.T) {
	s := handedOver(t)
	waits, other := s.job(browser, testtrain.Waiting), s.job(integration, testtrain.Waiting)
	s.readsPlan(s.plan())
	s.readsJobs(waits, other)
	s.next(s.tasks.EXPECT().Get(mock.Anything, taskID).Return(nil, fmt.Errorf("load: %w", errx.NotFound("task not found"))).Call)
	assert.Equal(t, testtrain.Over, s.look(), "the task was deleted")

	s = handedOver(t)
	s.readsPlan(s.plan())
	s.readsJobs(waits)
	s.addsMissing(&other)
	s.readsTask()
	s.readsPlan(s.plan())
	assert.Equal(t, testtrain.Working, s.look(), "its plan stopped before the other job")

	s.train.AskedAt = s.train.AskedAt.Add(-2 * testtrain.Storing)
	s.reads(s.plan(), waits)
	s.readsPlan(s.plan())
	assert.Equal(t, testtrain.Over, s.look(), "the other job was deleted")
}

// addsMissing: the jobs are added for the task, and what a newer plan does not need goes.
func (s *scene) addsMissing(js ...*testtrain.Job) {
	for _, j := range js {
		s.next(s.jobs.EXPECT().Add(mock.Anything, mock.MatchedBy(func(in *testtrain.Job) bool {
			return in.SHA == s.train.SHA && in.Kind == j.Kind && in.Run == j.Run && in.Gen == 1 && len(in.TaskIDs) == 1 && in.TaskIDs[0] == taskID
		})).Return(j, nil).Call)
	}
	p := s.plan()
	s.readsPlan(p)
	s.next(s.jobs.EXPECT().Leave(mock.Anything, p).Return(nil).Call)
}

// The plan stopped before a job, or one that lost its turn took the task off it.
func TestLook_AJobThatIsMissing(t *testing.T) {
	s := handedOver(t)
	theirs, ours, other := s.job(browser, testtrain.Waiting), s.job(browser, testtrain.Waiting), s.job(integration, testtrain.Waiting)
	theirs.TaskIDs = []bson.ObjectID{bson.NewObjectID()}
	ours.ID, ours.TaskIDs = theirs.ID, append(theirs.TaskIDs, taskID)
	s.readsPlan(s.plan())
	s.readsJobs(theirs)
	s.addsMissing(&ours, &other)
	s.readsTask()
	s.readsPlan(s.plan())
	assert.Equal(t, testtrain.Working, s.look())
}

func TestLook_NoTrain(t *testing.T) {
	trains, id := mocks.NewTrains(t), bson.NewObjectID()
	trains.EXPECT().Train(mock.Anything, "acme", id).Return(nil, nil, testtrain.ErrNoTrain).Once()
	step, err := (&testtrain.Looker{On: true, Trains: trains}).Look(t.Context(), "acme", id)
	require.NoError(t, err)
	assert.Equal(t, testtrain.Over, step)
}
