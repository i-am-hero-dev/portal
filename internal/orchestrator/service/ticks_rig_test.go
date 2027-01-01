package service_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// tickLater is enough for an event to be read, and for the wait for more of them.
const tickLater = 65 * time.Second

func newTick(id bson.ObjectID, at time.Time) *runnermodel.Tick {
	return &runnermodel.Tick{ID: id, At: at}
}

// ticker is a project whose orchestrator is one session.
type ticker struct {
	*world
	*runners
	ticks []model.Run // the ends of ticks that Store.EndTick took as news, in order
	known bool        // what Store.EndTick answers next: the end is stored already
}

func (s *ticker) session() bson.ObjectID { return s.started[len(s.started)-1].ID }

// added is the i-th run that was written down.
func (s *ticker) added(i int) model.Run {
	require.Greater(s.world.t, len(s.wrote.added), i)
	return s.wrote.added[i]
}

// endTicks captures the writes of Store.EndTick and states what Store.TickCost reads.
func (s *ticker) endTicks(cost float64) {
	a := mock.Anything
	store := s.cfg.Store.(*mocks.Store)
	store.EXPECT().EndTick(a, a).Unset()
	store.EXPECT().EndTick(a, a).RunAndReturn(func(_ context.Context, end *model.Run) (bool, error) {
		if s.known {
			return false, nil
		}
		s.ticks = append(s.ticks, *end)
		return true, nil
	}).Maybe()
	store.EXPECT().TickCost(a, a).Unset()
	store.EXPECT().TickCost(a, a).Return(cost, nil).Maybe()
}

// stored states the runs that the store reads now, the oldest first.
func (s *ticker) stored(runs ...model.Run) {
	newest := slices.Clone(runs)
	slices.Reverse(newest)
	s.read.runs, s.read.own, s.read.last = runs, newest, &newest[0]
}

// working states that the session is live and works on the tick.
func (s *ticker) working(tick *model.Run) {
	l := &orchestrator.LiveRun{OwnerID: "alice", Tick: newTick(tick.RunID, s.now())}
	if s.live != nil && s.day.Live != nil && s.day.Live[0] == s.session() {
		l.USD, l.High = s.live.USD, s.live.High
	}
	s.live, s.day.Live = l, []bson.ObjectID{s.session()}
}

// turnEnds: the turn of the last message is over, and the session has cost usd so far.
func (s *ticker) turnEnds(usd float64, answer string) {
	s.known = false // the end of this turn is not stored yet
	l := s.live
	now, tick := s.now(), *l.Tick
	l.USD, l.High = usd, l.High+10
	tick.EndedAt, tick.To, tick.Answer = &now, l.High, answer
	l.Tick, l.Idle = &tick, !l.Finishing && !l.Stopping
}

// over is a run as it is stored after its tick ended well.
func (s *ticker) over(r *model.Run, usd float64, state string) model.Run {
	out := *r
	out.Done, out.EndedAt, out.USD, out.State = true, s.now(), usd, state
	return out
}

// sessionEnds ends the live session; done: it finished its turn.
func (s *ticker) sessionEnds(done bool) {
	id := s.session()
	of, ours, err := s.svc.RunEnded(s.ctx, id)
	require.NoError(s.world.t, err)
	require.True(s.world.t, ours)
	require.Equal(s.world.t, s.project, of)
	s.live, s.day.Live = nil, nil // as stored from now on
	if done {
		s.handled = append(s.handled, id)
	}
}

// handOver puts into what Events.Between reads that a task was handed over for review now.
func (s *ticker) handOver(key string) {
	s.events = append(s.events, model.Event{Kind: model.EventReview, At: s.now(), TaskKey: key, Status: taskmodel.StatusReview})
}

// tick has one more hand-over happen, looks and returns the message.
func (s *ticker) tick(key string) string {
	s.skip += tickLater
	s.events = nil
	s.handOver(key)
	s.skip += tickLater
	s.wake()
	return s.texts[len(s.texts)-1]
}

// waitingSession is a project whose session had its first tick and waits.
func waitingSession(t *testing.T) (*ticker, model.Run) {
	w := newWorld(t)
	s := &ticker{world: w, runners: w.runners()}
	s.endTicks(0.20)
	w.on()
	w.set.WokenAt, w.set.WokenBy = w.set.OnAt, model.EventOn
	w.skip = noon().AddDate(0, 0, 1).Sub(w.now()) // what was saved is long ago
	w.wake()
	require.Len(t, s.texts, 1)
	assert.Contains(t, s.texts[0], "turned you on")
	first := s.added(0)
	s.stored(first)
	s.working(&first)
	assert.Equal(t, orchestrator.StatusRunning, w.state().Status)
	s.turnEnds(0.20, "I looked. <state>bob works on DEMO-9</state>")
	w.handled = []bson.ObjectID{first.RunID}
	w.wake()
	require.Len(t, s.ticks, 1)
	assert.Equal(t, "bob works on DEMO-9", s.ticks[0].State)
	assert.InDelta(t, 0.20, s.ticks[0].USD, 0.0001)
	s.known = true
	done := s.over(&first, 0.20, "bob works on DEMO-9")
	s.stored(done)
	s.read.lastState = &done
	require.Equal(t, orchestrator.StatusWaiting, w.state().Status)
	return s, done
}
