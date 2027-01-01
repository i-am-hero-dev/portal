package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
)

// An upload whose oldest answers were cut (hook cap) covers usage only from
// its first entry: a task interval before that is unknown, a later one is
// complete.
func TestNewTranscript_UsageFromWhenAnswersWereCut(t *testing.T) {
	ti := in(model.TurnInput{At: "2026-11-26T12:00:00Z", Role: "user", Text: "hi"})
	ti.Usage = &[]model.UsageInput{{At: "2026-11-26T12:00:01Z", Model: "m", Out: 7}}
	three, zero := 3, 0
	ti.UsageDropped = &three
	tr, err := model.NewTranscript(ti, "mac", now)
	require.NoError(t, err)
	require.NotNil(t, tr.UsageFrom)
	assert.Equal(t, "2026-11-26T12:00:01Z", tr.UsageFrom.Format(time.RFC3339))
	require.NotNil(t, tr.UsageThrough)

	ti.UsageDropped = &zero
	tr, err = model.NewTranscript(ti, "mac", now)
	require.NoError(t, err)
	assert.Nil(t, tr.UsageFrom, "nothing cut: complete from the start")
}

func TestSumTaskUsage_UncoveredTimeIsUnknown(t *testing.T) {
	at := func(m int) time.Time { return now.Add(time.Duration(m) * time.Minute) }
	ptr := func(v time.Time) *time.Time { return &v }
	entry := model.UsageEntry{At: at(30), Model: "claude-opus-5-5", Tokens: model.Tokens{Out: 100}}
	iv := func(from, to int) model.Interval {
		return model.Interval{SessionID: "s", From: at(from), To: ptr(at(to))}
	}
	cut := model.SessionUsage{SessionID: "s", Known: true, Usage: []model.UsageEntry{entry},
		From: ptr(at(20)), Through: ptr(at(60)), LastAt: at(60)}

	early := model.SumTaskUsage([]model.SessionUsage{cut}, []model.Interval{iv(0, 40)})
	assert.Equal(t, 1, early.Unknown, "the interval starts before the kept answers")
	assert.EqualValues(t, 100, early.Models[0].Out, "what is known is still summed")

	late := model.SumTaskUsage([]model.SessionUsage{cut}, []model.Interval{iv(25, 40)})
	assert.Zero(t, late.Unknown, "inside the covered time: complete")

	stale := model.SessionUsage{SessionID: "s", Known: true, Usage: []model.UsageEntry{entry},
		Through: ptr(at(40)), LastAt: at(90)}
	after := model.SumTaskUsage([]model.SessionUsage{stale}, []model.Interval{iv(50, 80)})
	assert.Equal(t, 1, after.Unknown, "work uploaded later without usage")
	before := model.SumTaskUsage([]model.SessionUsage{stale}, []model.Interval{iv(10, 35)})
	assert.Zero(t, before.Unknown, "the interval ended before the unmeasured part")
}

// A hook from before usage_dropped sends no count: a full cap's worth may
// have been cut silently, fewer cannot have been.
func TestNewTranscript_IntermediateHookAtTheCap(t *testing.T) {
	ti := in(model.TurnInput{At: "2026-11-26T12:00:00Z", Role: "user", Text: "hi"})
	full := make([]model.UsageInput, model.MaxUsage)
	for i := range full {
		full[i] = model.UsageInput{At: now.Add(timeSeconds(i)).Format(time.RFC3339), Model: "m", Out: 1}
	}
	ti.Usage = &full
	tr, err := model.NewTranscript(ti, "mac", now)
	require.NoError(t, err)
	assert.NotNil(t, tr.UsageFrom, "at the cap without a count: maybe cut")

	few := full[:10]
	ti.Usage = &few
	tr, err = model.NewTranscript(ti, "mac", now)
	require.NoError(t, err)
	assert.Nil(t, tr.UsageFrom, "under the cap: nothing was cut")
}

// A document stored before coverage was recorded has no Through: its known
// answers are summed, the session is unknown.
func TestSumTaskUsage_PreCoverageDocumentIsUnknown(t *testing.T) {
	to := now.Add(time.Hour)
	legacy := model.SessionUsage{SessionID: "s", Known: true, LastAt: to,
		Usage: []model.UsageEntry{{At: now.Add(time.Minute), Model: "claude-opus-5-5", Tokens: model.Tokens{Out: 5}}}}
	got := model.SumTaskUsage([]model.SessionUsage{legacy}, []model.Interval{{SessionID: "s", From: now, To: &to}})
	assert.Equal(t, 1, got.Unknown)
	require.Len(t, got.Models, 1)
	assert.EqualValues(t, 5, got.Models[0].Out)
}

// A session that made no answer since the task was claimed has nothing to sum.
func TestSumTaskUsage_IdleSession(t *testing.T) {
	claim := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		through time.Time
		idle    bool
	}{
		"ended before":        {claim.Add(-time.Minute), true},
		"seconds before":      {claim.Add(-2 * time.Second), false},
		"went on after claim": {claim.Add(time.Minute), false},
	} {
		u := model.SumTaskUsage([]model.SessionUsage{{SessionID: "s", Known: true, Through: &c.through, LastAt: c.through}}, []model.Interval{{SessionID: "s", From: claim}})
		assert.Equal(t, c.idle, u.Idle["s"], name)
		assert.Contains(t, u.Uploads, "s", name)
	}
}
