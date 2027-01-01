//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// A person writes to the waiting session, and the tick comes while it answers. The
// end of that answer says nothing about the tick, whatever became of its message.
func TestCommands_TheAnswerToAPersonIsNotTheEndOfATick(t *testing.T) {
	for name, receipts := range map[string][]string{
		"the message is on its way":     nil,
		"the message was written":       {proto.CommandDelivered},
		"nobody knows whether it came":  {proto.CommandUncertain},
		"written, then the answer lost": {proto.CommandDelivered, proto.CommandUncertain},
		"read after the answer":         {proto.CommandDelivered, proto.CommandExecuted},
	} {
		t.Run(name, func(t *testing.T) {
			s := newOrchestration(t)
			s.next()
			c := s.call(&proto.CommandRequest{Op: proto.CommandNext})
			require.True(t, c.Grant)
			for _, state := range receipts {
				s.call(&proto.CommandRequest{Op: proto.CommandReceipt, ID: c.Command.ID, Keeper: "k", State: state})
			}
			require.False(t, s.turnEnds("<state>I answered bob</state>", "what are you doing?"))
			tick := s.get().Orchestrator.Tick
			assert.Nil(t, tick.EndedAt)
			last := ""
			if len(receipts) > 0 {
				last = receipts[len(receipts)-1]
			}
			assert.Equal(t, last == proto.CommandDelivered || last == proto.CommandExecuted, tick.TakenAt != nil)
			require.True(t, s.turnEnds("<state>DEMO-2 is in review</state>", c.Command.Text), "its own turn")
			done := s.get().Orchestrator.Tick
			assert.Equal(t, s.seq, done.To)
			assert.Equal(t, "<state>DEMO-2 is in review</state>", done.Answer)
		})
	}
}

// Nothing is sent into a tick, and a session that was asked to end takes no message.
func TestNextTick_OnlyIntoAWaitingSession(t *testing.T) {
	s := newOrchestration(t)
	s.next()
	require.ErrorIs(t, s.store.NextTick(s.ctx, s.tenant, s.id, &model.Tick{ID: bson.NewObjectID(), At: utc.Now()}, "more"), runner.ErrNotIdle)
	require.ErrorIs(t, s.store.FinishSession(s.ctx, s.tenant, s.id, "of a busy one", utc.Now()), runner.ErrNotIdle)
	s = newOrchestration(t)
	require.Empty(t, s.get().Orchestrator.FinishWhy, "a refused end keeps no reason")
	require.NoError(t, s.store.FinishSession(s.ctx, s.tenant, s.id, "it is a day old", utc.Now()))
	require.ErrorIs(t, s.store.FinishSession(s.ctx, s.tenant, s.id, "a later reason", utc.Now()), runner.ErrNotIdle)
	require.Equal(t, "it is a day old", s.get().Orchestrator.FinishWhy)
	c := s.call(&proto.CommandRequest{Op: proto.CommandNext})
	require.Equal(t, proto.CommandFinish, c.Command.Kind)
	require.ErrorIs(t, s.store.NextTick(s.ctx, s.tenant, s.id, &model.Tick{ID: bson.NewObjectID(), At: utc.Now()}, "more"), runner.ErrNotIdle)
}

// What was waited for comes between the look at the run and its stop.
func TestStopOverdue_ALateTimeoutStopsNothingElse(t *testing.T) {
	old := utc.Now().Add(-model.TickWait)
	hour := utc.Now().Add(-model.OrchestratorTime)
	for name, c := range map[string]struct {
		at    time.Time
		taken bool
		then  func(s *orchestration)
		stops bool
	}{
		"nothing came":               {at: old, stops: true},
		"the agent took the message": {at: old, then: func(s *orchestration) { s.set(bson.D{{Key: model.TickField + ".takenAt", Value: utc.Now()}}) }},
		"no place is free for it":    {at: old, then: func(s *orchestration) { s.call(&proto.CommandRequest{Op: proto.CommandPending, Full: true}) }},
		"its turn ended":             {at: hour, taken: true, then: func(s *orchestration) { s.set(bson.D{{Key: model.TickEndedAtField, Value: utc.Now()}}) }},
		"the next tick began": {at: hour, taken: true, then: func(s *orchestration) {
			s.set(bson.D{{Key: model.TickField, Value: model.Tick{ID: bson.NewObjectID(), At: utc.Now()}}})
		}},
		"taken, but the hour is over": {at: hour, stops: true, then: func(s *orchestration) { s.set(bson.D{{Key: model.TickField + ".takenAt", Value: utc.Now()}}) }},
		"it was asked to end": {at: hour, taken: true, then: func(s *orchestration) {
			s.set(bson.D{{Key: model.TickEndedAtField, Value: utc.Now()}, {Key: model.FinishAtField, Value: utc.Now()}})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newOrchestration(t)
			s.next()
			s.set(bson.D{{Key: model.TickField + ".at", Value: c.at}})
			if c.taken {
				s.set(bson.D{{Key: model.TickField + ".takenAt", Value: c.at}})
			}
			seen := s.get()
			require.True(t, seen.Overdue(utc.Now()))
			if c.then != nil {
				c.then(s)
			}
			stopped, err := s.runs.StopOverdue(s.ctx, seen, utc.Now())
			require.NoError(t, err)
			assert.Equal(t, c.stops, stopped)
			assert.Equal(t, c.stops, s.get().CancelRequested)
			assert.Equal(t, c.stops, s.get().Orchestrator.TimedOut)
		})
	}
}

// A full computer moves the time of a tick, but not in a session whose token would
// end before the turn: that one is replaced.
func TestCommands_AnOldSessionDoesNotWaitForAPlace(t *testing.T) {
	for age, moves := range map[time.Duration]bool{time.Hour: true, model.OrchestratorSession: false} {
		s := newOrchestration(t)
		s.next()
		s.set(bson.D{{Key: "createdAt", Value: utc.Now().Add(-age)}})
		reply := s.call(&proto.CommandRequest{Op: proto.CommandPending, Full: true})
		assert.Equal(t, moves, reply.Full, age.String())
		assert.Equal(t, moves, s.get().Orchestrator.Tick.FullAt != nil, age.String())
	}
}
