package testtrain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
)

// The second hand-over is not noted yet, or its plan runs just now: the old failure is no
// answer to it.
func TestLook_AFailureOfTheRoundBefore(t *testing.T) {
	s := handedOver(t)
	red, green := s.failed(), s.job(integration, testtrain.Passed)
	s.moveTo(taskmodel.StatusInProgress)
	s.moveTo(taskmodel.StatusReview)
	s.reads(s.plan(), red, green)
	s.hears(red, green)
	assert.Equal(t, testtrain.Settling, s.look())
	assert.Zero(t, s.moves)
	assert.Equal(t, taskmodel.StatusReview, s.task.Status)

	// The plan runs between the read of the jobs and that of the task.
	s.readsPlan(s.plan(red, green))
	s.readsJobs(red, green)
	s.readsTask()
	s.train.Round, s.train.HandOver, s.train.Kinds[0].Run = s.task.Round(), bson.NewObjectID(), 1
	s.handOver = s.train.HandOver
	s.readsPlan(s.plan(red, green))
	assert.Equal(t, testtrain.Working, s.look())
	assert.Zero(t, s.moves)

	s.reads(s.plan(red, green), red, s.job(browser, testtrain.Waiting), green)
	s.readsPlan(s.plan(red, green))
	assert.Equal(t, testtrain.Working, s.look())

	second := s.failed()
	s.reads(s.plan(red, green), red, second, green)
	s.hears(second)
	s.asksToMove(s.plan(red, green, second), true)
	assert.Equal(t, testtrain.Over, s.look())
	assert.Equal(t, 1, s.moves, "it failed again")
	assert.Len(t, s.comments, 3)
}

func TestLook_SomebodyMovedTheTask(t *testing.T) {
	s := handedOver(t)
	red, green := s.failed(), s.job(integration, testtrain.Passed)
	s.reads(s.plan(), red, green)
	s.moveTo(taskmodel.StatusTodo) // after the look read it
	s.hears(red, green)
	s.refusesToMove(nil)
	assert.Equal(t, testtrain.Settling, s.look())

	s.reads(s.plan(red, green), red, green)
	s.readsPlan(s.plan(red, green))
	s.readsPlan(s.plan(red, green))
	assert.Equal(t, testtrain.Over, s.look())
	assert.Zero(t, s.moves)
}

func TestLook_TheMoveFails(t *testing.T) {
	s := handedOver(t)
	red, green := s.failed(), s.job(integration, testtrain.Passed)
	s.reads(s.plan(), red, green)
	s.hears(red, green)
	s.refusesToMove(errAway)
	s.lookFails(errAway)
	require.Len(t, s.comments, 2)

	s.reads(s.plan(red, green), red, green)
	s.readsPlan(s.plan(red, green))
	s.asksToMove(s.plan(red, green), true)
	assert.Equal(t, testtrain.Over, s.look())
	assert.Equal(t, 1, s.moves)
	assert.Len(t, s.comments, 2)
}

// Handed over a second time while in review: no move, so the round is the same.
func TestLook_AFailureOfTheReportBefore(t *testing.T) {
	s := handedOver(t)
	red, green := s.failed(), s.job(integration, testtrain.Passed)
	s.handOver = bson.NewObjectID()
	s.reads(s.plan(), red, green)
	s.hears(red, green)
	s.asksToMove(nil, false)
	assert.Equal(t, testtrain.Settling, s.look(), "stored, not noted yet")

	asked := s.plan(red, green)
	asked.Asked++
	s.reads(asked, red, green)
	s.readsPlan(asked)
	assert.Equal(t, testtrain.Working, s.look())
	assert.Zero(t, s.moves)
	assert.Empty(t, s.told)

	s.train.HandOver, s.train.Kinds[0].Run = s.handOver, 1
	s.reads(s.plan(red, green), red, s.job(browser, testtrain.Waiting), green)
	s.readsPlan(s.plan(red, green))
	assert.Equal(t, testtrain.Working, s.look())
}

// The new report is stored while the task moves back; its plan was not asked for yet.
func TestLook_ReportedMeanwhile(t *testing.T) {
	s := handedOver(t)
	red, green := s.failed(), s.job(integration, testtrain.Passed)
	s.reads(s.plan(), red, green)
	s.hears(red, green)
	s.moving = func() { s.handOver = bson.NewObjectID() }
	s.asksToMove(nil, false)
	assert.Equal(t, testtrain.Settling, s.look())
	assert.Zero(t, s.moves)
	assert.Empty(t, s.told)
}

func TestLook_WaitsForAPlanThatIsAskedFor(t *testing.T) {
	s := handedOver(t)
	red, green := s.failed(), s.job(integration, testtrain.Passed)
	asked := s.plan()
	asked.Asked++ // a push, not a report
	s.reads(asked, red, green)
	s.decides(&red, false)
	assert.Equal(t, testtrain.Working, s.look())
	assert.Zero(t, s.moves)
	assert.Empty(t, s.comments)

	d := newDesk(t)
	d.next(d.rows.EXPECT().Settle(mock.Anything, "acme", taskID, int64(2), int64(0)).Return(nil).Call)
	require.NoError(t, d.planner().Settle(t.Context(), "acme", taskID, 2, 0))

	settled := s.plan()
	settled.Asked, settled.Done = 2, 2
	s.reads(settled, red, green)
	s.hears(red, green)
	s.asksToMove(settled, true)
	assert.Equal(t, testtrain.Over, s.look(), "it changed nothing")
	assert.Equal(t, 1, s.moves)
}
