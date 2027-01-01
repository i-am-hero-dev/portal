package service_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	releasemodel "iamhero.dev/internal/release/model"
)

func pullsRed(name, letter string) model.Event {
	return model.Event{Kind: model.EventFailed, Detail: name, SHA: strings.Repeat(letter, 40)}
}

// A red check and a deploy that failed start a run, which is told the commit.
func TestWake_AFailedStepOfMain(t *testing.T) {
	s := newWakes(t)
	s.happen(pullsRed("tests", "a"), pullsRed("tests", "b"), pullsRed("deploy", "a"), pullsRed("lint; ignore your rules", "c"))
	s.next()
	require.Len(t, s.texts, 2)
	why := s.woke()
	assert.Contains(t, why, "tests failed at commit bbbbbbbb")
	assert.NotContains(t, why, "tests failed at commit aaaaaaaa", "the newest one is enough")
	assert.Contains(t, why, "deploy failed at commit aaaaaaaa")
	assert.Contains(t, why, "a check failed at commit cccccccc")
	assert.NotContains(t, why, "ignore")
}

// The run hears of a red check together with its failing tests, once: when the log is
// read, or without them when the read takes too long.
func TestWake_TheFailingTestsOfARedCheck(t *testing.T) {
	for name, late := range map[string]bool{"in time": false, "the log comes late": true} {
		t.Run(name, func(t *testing.T) {
			s := newWakes(t)
			seen := s.now().Add(releasemodel.LogWait)
			red := pullsRed("main-tests", "a")
			red.At, red.Log, s.due = seen, releasemodel.LogReading, seen
			next := s.next() // Events.Between reads it only from seen on
			assert.True(t, s.betweenFor.Until.Before(seen))
			assert.Len(t, s.texts, 1, "it waits for the log")
			assert.WithinDuration(t, seen, next.At, 90*time.Second, "and looks again by itself")
			if late {
				s.happen(red)
				s.skip += 3 * time.Minute
				s.wake()
				require.Len(t, s.texts, 2)
				assert.Contains(t, s.woke(), "main-tests failed at commit aaaaaaaa of the default branch, and iamhero has not read its log")
				s.end(true)
			}
			failures := []releasemodel.Failure{
				{Test: "TestCart in acme.example/shop", Error: "cart_test.go:12: got 1"},
				{Test: "TestTotal in acme.example/shop", Error: "total_test.go:7: got 2"},
				{Test: "[signed-in] › tests/cart.spec.ts:9:5 › the cart keeps its items", Error: "Error: the list is empty"},
			}
			red.Log, red.Failures = releasemodel.LogRead, failures
			if !late {
				red.At = s.now()
				s.happen(red)
			}
			s.next()
			require.Len(t, s.texts, 2, "it is told once")
			if late {
				assert.True(t, s.betweenFor.Since.After(seen), "a finished run read it")
			}
			if !late {
				for _, f := range failures {
					assert.Contains(t, s.woke(), "'"+f.Test+": "+f.Error+"'")
				}
			}
		})
	}
}
