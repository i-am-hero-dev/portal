package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Six sessions for tasks and one that only reviews: tasks start at 11, not at 12 or 13.
func TestHandWork_AcrossTheLimit(t *testing.T) {
	w := newLimitWorld(t, "1", "2", "3", "4", "5", "6")
	w.set.Reviewers = []string{"codex"}
	for i, step := range []struct{ pulls, messages int }{{11, 1}, {12, 1}, {13, 1}, {11, 2}} {
		w.work = w.work[:0]
		w.add("DEMO-9" + string(rune('0'+i)))
		w.pulls = step.pulls
		w.look()
		assert.Len(t, w.messages, step.messages, "look %d at %d", i, step.pulls)
	}
}

// A pull request that opens between the choice and the write, or between the write and the
// message, stops the start: no assignment stays and nothing is sent.
func TestHandWork_TheLimitIsCrossed(t *testing.T) {
	for name, hook := range map[string]func(w *limitWorld, cross func()){
		"before the write":   func(w *limitWorld, cross func()) { w.onRead = cross },
		"before the message": func(w *limitWorld, cross func()) { w.onAssign = cross },
	} {
		t.Run(name, func(t *testing.T) {
			w := newLimitWorld(t, "one")
			k := w.add("DEMO-90")
			w.pulls = 1
			hook(w, func() { w.pulls = 2 })
			w.look()
			assert.Nil(t, k.Assignment)
			assert.Empty(t, w.messages)
		})
	}
}

// lose stores an assignment whose message is not, as a look that was cut off leaves it.
func (w *limitWorld) lose(k *taskmodel.Task) {
	k.Assignment = &taskmodel.Assignment{ID: k.ID, SessionID: "one", MessageID: k.ID.Hex(), Note: orchestrator.WorkNote, ExpiresAt: utc.Now().Add(time.Hour)}
	w.unsent = []orchestrator.UnheldBack{{Task: k, Work: true, Unsent: true, At: w.now}}
}

// While the count fails a lost message waits; it goes out once when it can be counted.
func TestHandWork_ALostMessageWaitsForTheCount(t *testing.T) {
	for name, pulls := range map[string]int{"none open": 0, "one open": 1} {
		t.Run(name, func(t *testing.T) {
			w := newLimitWorld(t, "one")
			k := w.add("DEMO-90")
			w.work = nil
			w.lose(k)
			w.pulls, w.pullsErr = pulls, errStore
			w.look()
			require.NotNil(t, k.Assignment, "it stays")
			assert.Empty(t, w.messages)
			w.pullsErr = nil
			w.look()
			w.look()
			assert.Equal(t, []string{"one"}, w.messages)
		})
	}
}

// At the limit a lost message is taken back with its assignment.
func TestHandWork_ALostMessageAtTheLimit(t *testing.T) {
	w := newLimitWorld(t, "one")
	k := w.add("DEMO-90")
	w.work = nil
	w.lose(k)
	w.pulls = 2
	w.look()
	assert.Nil(t, k.Assignment)
	assert.Empty(t, w.messages)
}

// A count that fails after the write keeps the assignment: its message goes out once, later.
func TestHandWork_NotCountedAfterTheWrite(t *testing.T) {
	w := newLimitWorld(t, "one")
	k := w.add("DEMO-90")
	w.pulls = 1
	w.onAssign = func() { w.pullsErr = errStore }
	w.look()
	require.NotNil(t, k.Assignment, "it stays")
	assert.Empty(t, w.messages)
	w.pullsErr, w.work = nil, nil
	w.unsent = []orchestrator.UnheldBack{{Task: k, Work: true, Unsent: true, At: w.now}}
	w.look()
	w.look()
	assert.Equal(t, []string{"one"}, w.messages)
}

// A lost message that is taken back frees its task: the look reads the work again.
func TestHandWork_ReadsAgainAfterATakeBack(t *testing.T) {
	w := newLimitWorld(t, "one", "two")
	k := w.add("DEMO-90")
	freed := w.work[0]
	w.work = nil
	w.lose(k)
	w.pulls, w.busy = 1, map[string]bool{"one": true}
	w.onCancel = func() { w.work = []taskmodel.Task{freed} }
	w.look()
	assert.Equal(t, 2, w.scans)
	assert.Equal(t, []string{"two"}, w.messages)
}
