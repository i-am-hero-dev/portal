package service_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
)

func TestTranscriptDelta_CleanedPrefixKeepsOnlyNewTurns(t *testing.T) {
	a := newAsyncRig(t)
	first := make([]model.TurnInput, 3000)
	for i := range first {
		first[i] = user(i+1, fmt.Sprintf("turn %d", i+1))
	}
	second := user(3001, "redact "+leakedToken)
	third := user(3002, "finish")
	_, err := a.accept(t, first...)
	require.NoError(t, err)
	require.NoError(t, a.cleaner.Process(a.ctx, "s1", a.jobs.started[0].Version))
	stored, err := a.store.FindTranscript(a.ctx, "s1")
	require.NoError(t, err)
	require.NotNil(t, stored.Source)
	base := *stored.Source
	do := func(turns ...model.TurnInput) {
		t.Helper()
		usage := []model.UsageInput{{At: first[0].At, Model: "example-model", Out: 12}, {At: turns[len(turns)-1].At, Model: "example-model", Out: 34}}
		dropped := 2
		raw, marshalErr := json.Marshal(model.TranscriptInput{SessionID: "s1", Turns: turns, Usage: &usage, UsageDropped: &dropped})
		require.NoError(t, marshalErr)
		_, conflict, acceptErr := a.svc.AcceptDelta(a.ctx, raw, false, "mac", base)
		require.NoError(t, acceptErr)
		require.Nil(t, conflict)
	}
	do(second)
	do(second, third)
	do(second, third) // duplicate accepted before either copy is cleaned
	require.NoError(t, a.cleaner.Process(a.ctx, "s1", a.jobs.started[1].Version))
	require.NoError(t, a.cleaner.Process(a.ctx, "s1", a.jobs.started[2].Version))
	require.NoError(t, a.cleaner.Process(a.ctx, "s1", a.jobs.started[3].Version))
	got, err := a.store.TurnsRange(a.ctx, "s1", 0, 3002)
	require.NoError(t, err)
	usage := []model.UsageInput{{At: first[0].At, Model: "example-model", Out: 12}, {At: third.At, Model: "example-model", Out: 34}}
	dropped := 2
	expected, err := model.NewTranscript(&model.TranscriptInput{SessionID: "s1", Turns: append(first, second, third), Usage: &usage, UsageDropped: &dropped}, "mac", a.clk.Now())
	require.NoError(t, err)
	require.Equal(t, expected.Turns, got)
	updated, err := a.store.FindTranscript(a.ctx, "s1")
	require.NoError(t, err)
	require.True(t, updated.UsageKnown)
	require.Equal(t, expected.Usage, updated.Usage)
	require.Equal(t, expected.UsageFrom, updated.UsageFrom)
	require.Equal(t, expected.UsageThrough, updated.UsageThrough)
	require.NotContains(t, got[3000].Text, leakedToken)

	raw, err := json.Marshal(model.TranscriptInput{SessionID: "s1", Turns: []model.TurnInput{third}})
	require.NoError(t, err)
	_, conflict, err := a.svc.AcceptDelta(a.ctx, raw, false, "mac", model.TranscriptCursor{Count: 3500, Digest: "too far"})
	require.NoError(t, err)
	require.NotNil(t, conflict)
	require.Equal(t, 3002, conflict.Count)
}

func TestTranscriptDelta_RejectedSuffixRequestsFullUpload(t *testing.T) {
	a := newAsyncRig(t)
	_, err := a.accept(t, user(2, "first"), user(3, "second"))
	require.NoError(t, err)
	require.NoError(t, a.cleaner.Process(a.ctx, "s1", a.jobs.started[0].Version))
	prefix, err := a.store.FindTranscript(a.ctx, "s1")
	require.NoError(t, err)
	base := *prefix.Source
	late := user(1, "earlier subagent turn")
	raw, err := json.Marshal(model.TranscriptInput{SessionID: "s1", Turns: []model.TurnInput{late}})
	require.NoError(t, err)
	_, conflict, err := a.svc.AcceptDelta(a.ctx, raw, false, "mac", base)
	require.NoError(t, err)
	require.Nil(t, conflict)
	require.NoError(t, a.cleaner.Process(a.ctx, "s1", a.jobs.started[1].Version))
	turns, err := a.store.TurnsRange(a.ctx, "s1", 0, 10)
	require.NoError(t, err)
	require.Len(t, turns, 2)
	_, conflict, err = a.svc.AcceptDelta(a.ctx, raw, false, "mac", base)
	require.NoError(t, err)
	require.Equal(t, &model.TranscriptCursor{}, conflict)
	_, err = a.accept(t, late, user(2, "first"), user(3, "second"))
	require.NoError(t, err)
	require.NoError(t, a.cleaner.Process(a.ctx, "s1", a.jobs.started[2].Version))
	turns, err = a.store.TurnsRange(a.ctx, "s1", 0, 10)
	require.NoError(t, err)
	require.Len(t, turns, 3)
	require.Equal(t, late.Text, turns[0].Text)
}
