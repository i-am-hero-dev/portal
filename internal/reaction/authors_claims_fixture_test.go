package reaction_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

const (
	codex, claude       = "codex-1", "s1"
	opus, sonnet, fable = "claude-opus-5-6", "claude-sonnet-5-6", "claude-fable-5-2"
)

// clock is a time on the day of the tests.
func clock(h, m, s int) time.Time { return time.Date(2026, 12, 1, h, m, s, 0, time.UTC) }

// held is what the stores know of one task. An actor tok#<id> is the session <id>, and
// any other actor is nobody's.
type held struct {
	intervals []eventmodel.Interval
	claims    []taskmodel.ClaimSpan
	usage     []eventmodel.SessionUsage
	runs      []*runnermodel.Run
	by        []reaction.Reporter
	next      string   // the session that tok#s1 is from half past three on
	between   []string // the sessions that tok#s1 had between
	idle      []string // the sessions without a prompt or a tool call
}

func (h *held) workers(t *testing.T) *reaction.Workers {
	t.Helper()
	ivs, usage, over := mocks.NewIntervals(t), mocks.NewUsage(t), mocks.NewHandOvers(t)
	act, runs := mocks.NewActivity(t), mocks.NewTaskRuns(t)
	ivs.EXPECT().IntervalsForTasks(mock.Anything, mock.Anything).Return(h.intervals, nil)
	runs.EXPECT().CostRuns(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, ids []bson.ObjectID) (map[bson.ObjectID]runnermodel.CostRuns, error) {
			return map[bson.ObjectID]runnermodel.CostRuns{ids[0]: {Runs: h.runs}}, nil
		})
	over.EXPECT().HandedOver(mock.Anything, mock.Anything).Return(reaction.HandOver{Claims: h.claims, By: h.by}, nil)
	usage.EXPECT().UsageBySessions(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, ids []string, _ eventmodel.UsageRange) (out []eventmodel.SessionUsage, _ error) {
			for i := range h.usage {
				if slices.Contains(ids, h.usage[i].SessionID) {
					out = append(out, h.usage[i])
				}
			}
			return out, nil
		}).Maybe()
	if h.next != "" {
		later := mock.MatchedBy(func(at time.Time) bool { return !at.Before(clock(3, 30, 0)) })
		act.EXPECT().SessionOfActor(mock.Anything, "tok#"+claude, later).Return(h.next, nil)
	}
	for _, id := range []string{codex, claude} {
		act.EXPECT().SessionOfActor(mock.Anything, "tok#"+id, mock.Anything).Return(id, nil).Maybe()
	}
	act.EXPECT().SessionOfActor(mock.Anything, mock.Anything, mock.Anything).Return("", nil).Maybe()
	act.EXPECT().SessionsOfActor(mock.Anything, "tok#"+claude, mock.Anything, mock.Anything).Return(h.between, nil).Maybe()
	act.EXPECT().SessionsOfActor(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	// Usage that ends early lacks something.
	act.EXPECT().WorkedBetween(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, id string, _, _ time.Time) (bool, error) {
			return !slices.Contains(h.idle, id), nil
		}).Maybe()
	return &reaction.Workers{Intervals: ivs, Usage: usage, HandOvers: over, Activity: act, Tokens: mocks.NewRunTokens(t), Runs: runs}
}

func (h *held) authors(t *testing.T, commit time.Time) (reaction.Authors, error) {
	t.Helper()
	return h.workers(t).Authors(tenant.Set(t.Context(), "alice"), &reaction.Record{TaskID: bson.NewObjectID(), CommittedAt: commit, CreatedAt: clock(5, 0, 0)})
}

// pick asks for a Claude review of the commit.
func (h *held) pick(t *testing.T, commit time.Time) (string, error) {
	t.Helper()
	commits := mocks.NewCommits(t)
	commits.EXPECT().Find(mock.Anything, mock.Anything, "acme/shop", mock.Anything).Return(reaction.Commit{SHA: "1a2b3c4d5e6f", At: commit}, nil)
	p := &reaction.ClaudePick{
		Authors: h.workers(t), Commits: commits, Now: func() time.Time { return clock(5, 0, 0) },
		Repos: func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/shop"}, nil },
	}
	return p.Pick(tenant.Set(t.Context(), "alice"), &taskmodel.Task{ID: bson.NewObjectID()}, "1a2b3c4d5e6f")
}

func interval(id string, from, to time.Time) eventmodel.Interval {
	return eventmodel.Interval{SessionID: id, From: from, To: &to}
}

func claim(id string, from, to time.Time) taskmodel.ClaimSpan {
	return taskmodel.ClaimSpan{ActorID: "tok#" + id, From: from, To: to, Own: true}
}

func said(at time.Time, m string) eventmodel.UsageEntry {
	return eventmodel.UsageEntry{At: at, Model: m}
}

func helped(at time.Time, m string) eventmodel.UsageEntry {
	return eventmodel.UsageEntry{At: at, Model: m, Sidechain: true}
}

// used is all the usage of a session, uploaded a second after its last answer.
func used(id string, us ...eventmodel.UsageEntry) eventmodel.SessionUsage {
	last := us[len(us)-1].At
	return eventmodel.SessionUsage{SessionID: id, Known: true, Usage: us, LastAt: last, Through: &last, UpdatedAt: last.Add(time.Second)}
}
