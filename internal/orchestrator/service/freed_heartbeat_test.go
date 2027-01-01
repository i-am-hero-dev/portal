package service_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
)

// stands puts hand-overs that nobody reviews since half a day into what Events.Stuck reads.
func (s *ticker) stands(keys ...string) {
	for _, key := range keys {
		s.stuck = append(s.stuck, model.Event{Kind: model.EventUnreviewed, TaskKey: key, At: s.now().Add(-12 * time.Hour)})
	}
}

// passedOver ends the newest run, told of these, and states that it did nothing about missed.
func (s *ticker) passedOver(told []model.Reason, missed ...string) {
	s.finishTold(told...)
	s.earlier[len(s.earlier)-1].Log.Missed = missed
}

func TestWake_ATaskOnHoldIsNotInReview(t *testing.T) {
	s := newWakes(t)
	s.stands("DEMO-21")
	s.beat()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-21 is in review and nobody reviews it")
	assert.Contains(t, s.woke(), "each task gets a step now or its line `KEY: reason` in the WAL entry")
}

func TestWake_ACommitOfAHeldTaskHoldsMain(t *testing.T) {
	s := newWakes(t)
	releases := svcmocks.NewReleases(t)
	commit := &releasemodel.Commit{SHA: "a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0", At: s.now().Add(-time.Hour)}
	releases.EXPECT().Candidate(mock.Anything, s.project).Return(&release.State{Answer: release.Answer{Blocked: &release.Block{Reason: release.ReasonNoReview, Commit: commit, Tasks: []string{"DEMO-2"}}}}, nil)
	s.cfg.Releases = releases
	s.build()
	s.stuck = []model.Event{{Kind: model.EventHoldsMain, TaskKey: "DEMO-2", SHA: commit.SHA, Detail: string(release.ReasonNoReview), At: commit.At}}
	s.beat()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 holds main at commit "+commit.SHA+" (not_reviewed) and nobody works on it")
	require.NotNil(t, s.stuckFor.Holds)
	assert.Equal(t, commit.SHA, s.stuckFor.Holds.SHA)
	assert.Equal(t, []string{"DEMO-2"}, s.stuckFor.HoldsTasks)
}

// A run that has a step for one named task and a reason for the other covered them all.
func TestWake_ARunThatAnsweredEachNamedTask(t *testing.T) {
	s := newWakes(t)
	s.stands("DEMO-21", "DEMO-22")
	s.beat()
	require.Len(t, s.texts, 2)
	for _, key := range []string{"DEMO-21", "DEMO-22"} {
		assert.Contains(t, s.woke(), key+" is in review and nobody reviews it")
	}
	assert.ElementsMatch(t, []string{"DEMO-21", "DEMO-22"}, s.newest().Log.Asks, "both ask for an answer")
	s.passedOver([]model.Reason{about(model.EventUnreviewed, "DEMO-21"), about(model.EventUnreviewed, "DEMO-22")})
	s.beat()
	assert.Len(t, s.texts, 2, "nothing is told again")
}

// The next heartbeat names again what the run passed over, and only that. No more than two
// such runs are told in 6 hours.
func TestWake_WhatARunPassedOverIsToldOnceMore(t *testing.T) {
	s := newWakes(t)
	since := s.toldSince()
	first, both := about(model.EventUnreviewed, "DEMO-21"), about(model.EventUnreviewed, "DEMO-22")
	s.stands("DEMO-21", "DEMO-22")
	s.beat()
	require.Len(t, s.texts, 2)
	s.passedOver([]model.Reason{first, both}, "DEMO-21")

	s.beat()
	require.Len(t, s.texts, 3)
	assert.Contains(t, s.woke(), "DEMO-21 is in review and nobody reviews it")
	assert.NotContains(t, s.woke(), "DEMO-22", "the run gave a reason")
	s.passedOver([]model.Reason{first}, "DEMO-21")
	s.beat()
	require.Len(t, s.texts, 3, "two runs were told")
	s.skip += 3 * time.Hour
	oldest := s.earlier[0]
	s.earlier = s.earlier[1:] // older than what is asked from then
	s.beat()
	require.Len(t, s.texts, 4, "the first of them was more than 6 hours ago")
	assert.True(t, since.After(oldest.Through))
	s.passedOver([]model.Reason{first, both}, "DEMO-21") // the oldest one covered DEMO-22
	second := s.earlier[0]
	s.earlier = s.earlier[1:]
	s.beat()
	require.Len(t, s.texts, 5, "the second one too")
	assert.True(t, since.After(second.Through))
	s.passedOver([]model.Reason{first}, "DEMO-21")
	s.beat()
	assert.Len(t, s.texts, 5, "two in the last 6 hours")
}

// A log that could not be read to its end does not say what the run missed.
func TestWake_ARunWithAnUnreadLogWasTold(t *testing.T) {
	s := newWakes(t)
	s.stands("DEMO-21")
	s.beat()
	require.Len(t, s.texts, 2)
	s.passedOver([]model.Reason{about(model.EventUnreviewed, "DEMO-21")})
	s.earlier[0].Log.Partial = true
	s.beat()
	assert.Len(t, s.texts, 2)
}

// A log from before the session was kept with the reason names only the task.
func TestWake_TheHeartbeatKnowsASilenceToldBeforeTheSessionWasKept(t *testing.T) {
	for who, again := range map[string]bool{"": false, "s8": true} {
		t.Run(fmt.Sprintf("told of %q", who), func(t *testing.T) {
			s := newWakes(t)
			s.stuck = []model.Event{{Kind: model.EventStuck, TaskKey: "DEMO-2", SessionID: "s7", At: s.now()}}
			s.beat()
			require.Len(t, s.texts, 2)
			assert.Contains(t, s.woke(), "DEMO-2 may be stuck: session s7 went silent")
			s.finishTold(model.Reason{Kind: model.EventStuck, TaskKey: "DEMO-2", Who: "s7"})
			s.earlier[0].Log.Woke = []model.Reason{{Kind: model.EventStuck, TaskKey: "DEMO-2", Who: who}}
			s.beat()
			assert.Len(t, s.texts, map[bool]int{false: 2, true: 3}[again])
		})
	}
}
