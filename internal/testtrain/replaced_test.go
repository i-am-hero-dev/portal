package testtrain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
)

// replaced is the plan after a push: another commit took the place of this one.
func (s *scene) replaced() *testtrain.Plan {
	p := s.plan()
	p.Trains[0].Stale = true
	p.Trains = append(p.Trains, trainOf(shaB, kinds()[1]))
	p.Turn, p.Ended, p.Gen = 2, 2, 2
	return p
}

// A push takes the place of the commit while a look at it is under way. It is no move and
// no report, so the task itself looks the same.
func TestLook_ReplacedMeanwhile(t *testing.T) {
	// Whether the push came after the jobs or after the task were read, the look learns it from
	// the same refusal. The order inside the store is checked in the storage package.
	refused := func(s *scene, js []testtrain.Job) {
		s.reads(s.plan(), js...)
		s.decides(&js[0], false)
	}
	for name, c := range map[string]struct {
		state    string // of the browser job
		script   func(s *scene, js []testtrain.Job)
		comments int
	}{
		"after the jobs were read":        {testtrain.Failed, refused, 0},
		"after the task was read":         {testtrain.Failed, refused, 0},
		"passed, after the task was read": {testtrain.Passed, refused, 0},
		"before the move": {testtrain.Failed, func(s *scene, js []testtrain.Job) {
			s.reads(s.plan(js[0]), js...) // the task has the comment on the browser tests already
			s.hears(js[1])
			s.asksToMove(s.replaced(), false)
		}, 1},
		"passed, after the comments": {testtrain.Passed, func(s *scene, js []testtrain.Job) {
			s.reads(s.plan(), js...)
			s.hears(js...)
			s.readsPlan(s.replaced())
		}, 2},
		"failed, the push is only asked for": {testtrain.Failed, func(s *scene, js []testtrain.Job) {
			s.reads(s.plan(), js...)
			s.hears(js...)
			asked := s.plan(js...)
			asked.Asked++
			s.asksToMove(asked, false)
		}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			s := handedOver(t)
			state := s.failed()
			if c.state == testtrain.Passed {
				state = s.job(browser, testtrain.Passed)
			}
			c.script(s, []testtrain.Job{state, s.job(integration, testtrain.Passed)})
			s.look()
			assert.Zero(t, s.moves)
			assert.Equal(t, taskmodel.StatusReview, s.task.Status)
			assert.Empty(t, s.told)
			assert.Empty(t, s.started)
			assert.Len(t, s.comments, c.comments)
		})
	}
}

// The comment was not stored, or it was and the answer got lost: the look cannot tell. It says
// the same under the same id once more, and the task keeps one of them.
func TestLook_StoppedBeforeTheComment(t *testing.T) {
	s := handedOver(t)
	red, green := s.failed(), s.job(integration, testtrain.Passed)
	s.reads(s.plan(), red, green)
	s.decides(&red, true)
	s.decides(&green, true)
	s.readsPlan(s.noted(false, red, green))
	s.writes(&red, errAway)
	s.lookFails(errAway)
	assert.Zero(t, s.moves)
	require.Len(t, s.comments, 1)
	lost := s.comments[0]
	s.comments = nil

	s.readsPlan(s.noted(false, red, green))
	s.says(red, green)
	s.readsJobs(red, green)
	s.readsTask()
	s.readsPlan(s.plan(red, green))
	s.asksToMove(s.plan(red, green), true)
	assert.Equal(t, testtrain.Over, s.look())
	require.Len(t, s.comments, 2)
	assert.Equal(t, lost, s.comments[0])
	assert.NotEqual(t, lost.id, s.comments[1].id)
	assert.Equal(t, 1, s.moves)
}

// It was decided while the commit counted, and the process stopped before the comment was
// there. Then the commit is replaced: the comment is said once, and nothing else follows.
func TestLook_ADecidedCommentIsTold(t *testing.T) {
	s := handedOver(t)
	red, green := s.failed(), s.job(integration, testtrain.Passed)
	s.reads(s.plan(), red, green)
	s.decides(&red, true)
	s.decides(&green, true)
	s.readsPlan(s.noted(false, red, green))
	s.writes(&red, errAway)
	s.lookFails(errAway)
	s.comments = nil // it was not stored

	s.train.Stale = true
	for _, p := range []*testtrain.Plan{s.noted(false, red, green), s.plan(red, green)} {
		s.readsPlan(p)
		if !p.Say[0].Told {
			s.says(red, green)
		}
		s.next(s.jobs.EXPECT().Leave(mock.Anything, p).Return(nil).Call)
		assert.Equal(t, testtrain.Over, s.look())
	}
	assert.Len(t, s.comments, 2)
	assert.Zero(t, s.moves)
	assert.Empty(t, s.told)

	deleted := s.job(browser, testtrain.Failed)
	p := s.noted(false, deleted)
	s.readsPlan(p)
	s.next(s.jobs.EXPECT().Get(mock.Anything, "acme", deleted.ID).Return(nil, testtrain.ErrNoJob).Call)
	s.notesTold(&deleted)
	s.next(s.jobs.EXPECT().Leave(mock.Anything, p).Return(nil).Call)
	assert.Equal(t, testtrain.Over, s.look(), "its job was deleted")
	assert.Len(t, s.comments, 2)
}
