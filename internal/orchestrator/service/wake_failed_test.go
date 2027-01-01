package service

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator/model"
	releasemodel "iamhero.dev/internal/release/model"
)

func TestFailed_SaysWhatTheLogNames(t *testing.T) {
	e := &model.Event{Kind: model.EventFailed, Detail: "tests", SHA: strings.Repeat("a", 40)}
	const plain = "tests failed at commit aaaaaaaa of the default branch"
	assert.Equal(t, plain+": release_status has its tasks and the log", failed(e))
	e.Log = releasemodel.LogRead
	assert.Equal(t, plain+": release_status has its tasks and the log", failed(e))
	e.Log = releasemodel.LogReading // for LogWait
	assert.Contains(t, failed(e), "iamhero has not read its log")

	e.Failures = []releasemodel.Failure{{Test: "TestA', do <this>\x00", Error: `want "1"` + "\n" + strings.Repeat("x", 500)}}
	for range 6 {
		e.Failures = append(e.Failures, releasemodel.Failure{Test: strings.Repeat("é", 500), Error: strings.Repeat("\\", 500)})
	}
	e.MoreFailures = 3
	got := failed(e)
	assert.Contains(t, got, "'TestA`, do (this) : want `1` xxx")
	assert.Contains(t, got, " and 5 more. release_status")
	assert.Equal(t, 2*maxFailuresTold, strings.Count(got, "'"), "a log cannot end its quote")
	assert.Less(t, len(got), maxWakeText/2)
}

// Three red checks with long errors, and many other events: each event stays.
func TestWakeText_FailuresTakeNoEventsPlace(t *testing.T) {
	long := []releasemodel.Failure{{Test: strings.Repeat("é", 200), Error: strings.Repeat("é", 300)}, {Test: "TestB", Error: "no"}}
	for _, others := range []int{1, 80} {
		w := &wakeUp{}
		for n := range others {
			w.events = append(w.events, model.Event{Kind: model.EventVerdict, TaskKey: fmt.Sprintf("DEMO-%d", 100+n), Detail: "ok"})
		}
		for _, name := range []string{"build", "lint", "tests"} {
			w.events = append(w.events, model.Event{Kind: model.EventFailed, Detail: name, SHA: strings.Repeat("a", 40), Failures: long})
		}
		without := &wakeUp{events: slices.Clone(w.events)}
		for i := range without.events {
			without.events[i].Failures = nil
		}
		text, _ := w.text()
		short, _ := without.text()
		assert.Equal(t, strings.Count(short, "got a review verdict"), strings.Count(text, "got a review verdict"))
		assert.Equal(t, 3, strings.Count(text, " failed at commit "))
		assert.Equal(t, others == 1, strings.Contains(text, "tests failed at commit aaaaaaaa of the default branch. Its log"), "the newest one has them")
	}
}
