package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

var errStore = errors.New("the store went away")

// The night it is made for: no event at all. The next look comes within the heartbeat of one
// minute and fills the session that waited for its limit.
func TestHandWork_AFreeSessionIsFilledWithoutAnEvent(t *testing.T) {
	r := newHand(t, "one")
	r.set.Heartbeat = 1
	k := r.startable("DEMO-90", taskmodel.PriorityMedium)
	r.seesAble(nil)
	next := r.look()
	require.Empty(t, r.given, "the session waits for its limit")
	r.soon(next, time.Minute)

	r.sees("one") // the limit ended: that is no event
	r.gives("one", k)
	r.look()
	require.Equal(t, []string{"one:DEMO-90"}, r.takers())
	h := r.given[0]
	assert.True(t, h.Work)
	assert.Equal(t, time.Hour, h.For)
}

func TestHandWork_InOrder(t *testing.T) {
	r := newHand(t, "one", "two")
	high := r.startable("DEMO-94", taskmodel.PriorityHigh)
	medium := r.startable("DEMO-95", taskmodel.PriorityMedium)
	r.startable("DEMO-93", taskmodel.PriorityLow)
	r.sees("one", "two")
	r.gives("one", high)
	r.gives("two", medium)
	r.look()
	assert.Equal(t, []string{"one:DEMO-94", "two:DEMO-95"}, r.takers())
}

// A session that gave the task away does not get it; another one does.
func TestHandWork_ARefusalStands(t *testing.T) {
	r := newHand(t, "one", "two")
	k := r.startable("DEMO-90", taskmodel.PriorityMedium)
	r.work[0].Refusals = []taskmodel.Refusal{{SessionID: "one", At: k.CreatedAt.Add(time.Second)}}
	r.sees("one", "two")
	r.gives("two", k)
	r.look()
	assert.Equal(t, []string{"two:DEMO-90"}, r.takers())
}

// The refusal was about the step to settle the text; a text answered later, or an answer of
// the owner, makes the session free to have the task again.
func TestSettle_ARefusalIsAboutTheStep(t *testing.T) {
	for name, later := range map[string]func(k *taskmodel.Task, at time.Time){
		"the text was answered": func(k *taskmodel.Task, at time.Time) {
			k.Reading = &taskmodel.Reading{SessionID: "reader", Outcome: taskmodel.ReadingReady, AnsweredAt: &at}
		},
		"the owner answered": func(k *taskmodel.Task, at time.Time) {
			k.Questions = []taskmodel.Question{{ID: "Q1", AskedAt: at, Answer: "The first", AnsweredAt: &at}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t, "one")
			k := r.startable("DEMO-90", taskmodel.PriorityHigh)
			r.work[0].Refusals = []taskmodel.Refusal{{SessionID: "one", At: k.CreatedAt.Add(time.Second)}}
			r.sees("one")
			r.look()
			require.Empty(t, r.given)
			later(&r.work[0], k.CreatedAt.Add(2*time.Second))
			r.sees("one")
			r.gives("one", k)
			r.look()
			assert.Equal(t, []string{"one:DEMO-90"}, r.takers())
		})
	}
}

// The session that may not have the task, such as the reader of its text, is passed over.
func TestHandWork_TheReaderDoesNotGetTheWork(t *testing.T) {
	r := newHand(t, "one", "two")
	k := r.startable("DEMO-90", taskmodel.PriorityHigh)
	r.give = func(_ context.Context, h *orchestrator.HandOut) error {
		if h.SessionID == "one" {
			return orchestrator.ErrNotThisSession
		}
		return nil
	}
	r.sees("one", "two")
	r.gives("two", k)
	r.look()
	assert.Equal(t, []string{"two:DEMO-90"}, r.takers())
}

// A task whose text nobody read has nothing for a session: no session is kept for it, and
// the next task goes out. The question about critical work asks the same gate.
func TestHandWork_NoSessionIsKeptForAnUnreadTask(t *testing.T) {
	r := newHand(t, "one")
	unread := r.startable("DEMO-90", taskmodel.PriorityHigh)
	r.mayStart = func(k *taskmodel.Task) error {
		if k.ID == unread.ID {
			return orchestrator.ErrTakenMeanwhile
		}
		return nil
	}
	r.sees("one")
	next := r.look()
	assert.Empty(t, r.reserved, "another project can have the session now")
	assert.Empty(t, r.given)
	r.soon(next, time.Hour)

	low := r.startable("DEMO-91", taskmodel.PriorityLow)
	r.sees("one")
	r.gives("one", low)
	r.look()
	assert.Equal(t, []string{"one:DEMO-91"}, r.takers())
}

func TestHandWork_CriticalStopsTheRest(t *testing.T) {
	r := newHand(t, "one", "two")
	r.critical = true
	r.startable("DEMO-91", taskmodel.PriorityHigh)
	r.sees("one", "two")
	next := r.look()
	assert.Empty(t, r.given, "a critical step that nobody has stops the rest")
	r.soon(next, time.Minute)

	urgent := r.startable("DEMO-92", taskmodel.PriorityCritical)
	r.sees("one", "two")
	r.gives("one", urgent)
	r.look()
	assert.Equal(t, []string{"one:DEMO-92"}, r.takers(), "another critical one goes out")
}

// When the critical tasks cannot be read only critical work goes out, and lost messages of
// other work are neither sent nor taken back.
func TestHandWork_CriticalNotRead(t *testing.T) {
	r := newHand(t, "one", "two")
	r.criticalErr = errStore
	r.lost("DEMO-70", taskmodel.PriorityLow, "two")
	r.startable("DEMO-91", taskmodel.PriorityHigh)
	r.sees("one")
	next := r.look()
	assert.Empty(t, r.given)
	assert.Empty(t, r.sent)
	r.soon(next, time.Minute)
}

// One look gives the critical task to a session. The other one does not wait for the
// heartbeat.
func TestHandWork_TheSecondSeatAfterACritical(t *testing.T) {
	r := newHand(t, "one", "two")
	r.critical = true
	urgent := r.startable("DEMO-80", taskmodel.PriorityCritical)
	low := r.startable("DEMO-91", taskmodel.PriorityLow)
	r.sees("one", "two")
	r.gives("one", urgent)
	next := r.look()
	require.Equal(t, []string{"one:DEMO-80"}, r.takers())
	r.soon(next, time.Minute)
	r.critical, r.work = false, r.work[1:]
	r.sees("two")
	r.gives("two", low)
	r.look()
	assert.Equal(t, []string{"one:DEMO-80", "two:DEMO-91"}, r.takers())
}

func TestHandWork_CriticalComesBeforeABack(t *testing.T) {
	r := newHand(t, "one")
	r.critical = true
	back := r.back("DEMO-81", taskmodel.PriorityLow, "")
	urgent := r.startable("DEMO-90", taskmodel.PriorityCritical)
	r.sees("one")
	r.gives("one", urgent)
	r.look()
	assert.Equal(t, []string{"one:DEMO-90"}, r.takers(), "the back waits while the critical one is open")
	assert.Empty(t, r.reasons(back.Task))
}
