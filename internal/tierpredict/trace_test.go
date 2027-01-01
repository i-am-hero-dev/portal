package tierpredict_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/pkg/logctx"

	. "iamhero.dev/internal/tierpredict" //nolint:revive // outside the package only to use its mocks
)

// Every line of a run carries the same keys, so one grep on the task key or
// the gen finds the whole story, and the steps are all there.
func TestRun_LogsEveryStepWithTheSameKeys(t *testing.T) {
	r := newRig(t, longText, `{"split":[{"id":"a","title":"A","tier":"fix"},{"id":"b","title":"B","tier":"infra"}],"reason":"two kinds"}`)
	core, logs := observer.New(zap.DebugLevel)
	r.p.Log = zap.New(core)
	r.in.Trigger = TriggerEdit
	require.NoError(t, r.p.Run(r.ctx, r.in))

	msgs := make([]string, 0, len(logs.All()))
	for _, e := range logs.All() {
		m := e.ContextMap()
		assert.Equal(t, "P-1", m["task"], e.Message)
		assert.Equal(t, r.in.TaskID, m["task_id"], e.Message)
		assert.Equal(t, r.in.Gen, m["gen"], e.Message)
		assert.Equal(t, TriggerEdit, m["trigger"], e.Message)
		msgs = append(msgs, e.Message)
	}
	assert.Equal(t, []string{
		"tier prediction: started", "tier prediction: set read",
		"tier prediction: model answered mixed", "tier prediction: mixed resolved",
		"tier prediction: written", "tier prediction: finished",
	}, msgs)
	assert.Equal(t, StateApplied, logs.FilterMessage("tier prediction: finished").All()[0].ContextMap()["final_state"])
}

// A refused answer is a warning with its reason, the retry is another call.
func TestRun_RefusedAnswerIsLoggedAsAWarning(t *testing.T) {
	r := newRig(t, longText, `{"tier":"cicd","reason":"r"}`, `{"tier":"fix","reason":"ok"}`)
	core, logs := observer.New(zap.DebugLevel)
	r.p.Log = zap.New(core)
	require.NoError(t, r.p.Run(r.ctx, r.in))
	refused := logs.FilterMessage("tier prediction: answer refused").All()
	require.Len(t, refused, 1)
	assert.Equal(t, "unknown_tier", refused[0].ContextMap()["refusal_kind"])
}

// Nothing the model wrote and nothing from the task goes to a log: not the
// reason, not a part title, not the text of a refusal that echoes the answer.
func TestRun_LogsCarryNoModelOrTaskText(t *testing.T) {
	const leak = "LEAKME-secret-text"
	r := newRig(t, longText,
		`{"tier":"`+leak+`","reason":"`+leak+`"}`,
		`{"split":[{"id":"a","title":"`+leak+` one","tier":"fix"},{"id":"b","title":"`+leak+` two","tier":"infra"}],"reason":"`+leak+` why"}`)
	core, logs := observer.New(zap.DebugLevel)
	r.p.Log = zap.New(core)
	require.NoError(t, r.p.Run(r.ctx, r.in))
	require.NotEmpty(t, logs.All())
	for _, e := range logs.All() {
		assert.NotContains(t, e.Message, leak)
		for k, v := range e.ContextMap() {
			assert.NotContains(t, k+"="+fmt.Sprint(v), leak, e.Message)
		}
	}
}

// The same for settling an old proposal.
func TestSettler_LogsCarryNoModelText(t *testing.T) {
	const leak = "LEAKME-secret-text"
	r := newRig(t, longText)
	s := r.proposedWithQuestion(t)
	r.runs.stored(r.in.TaskID, r.in.Gen).Reason = leak
	r.runs.stored(r.in.TaskID, r.in.Gen).Parts = []Part{{ID: "a", Title: leak, Tier: "fix"}, {ID: "b", Title: leak, Tier: "infra"}}
	core, logs := observer.New(zap.DebugLevel)
	s.Log = zap.New(core)
	require.NoError(t, s.Run(r.ctx))
	require.NotEmpty(t, logs.All())
	for _, e := range logs.All() {
		for k, v := range e.ContextMap() {
			assert.NotContains(t, k+"="+fmt.Sprint(v), leak, e.Message)
		}
	}
}

// The run's lines carry the trace id of the context they run in (the activity
// interceptor puts it there), so they can be found with the other lines of the
// same piece of work.
func TestRun_LinesCarryTheTraceID(t *testing.T) {
	r := newRig(t, longText, `{"tier":"fix","reason":"small"}`)
	core, logs := observer.New(zap.DebugLevel)
	r.p.Log = zap.New(core)
	ctx := logctx.New(r.ctx)
	require.NoError(t, r.p.Run(ctx, r.in))
	for _, e := range logs.All() {
		assert.Equal(t, logctx.TraceID(ctx), e.ContextMap()["trace_id"], e.Message)
	}
}
