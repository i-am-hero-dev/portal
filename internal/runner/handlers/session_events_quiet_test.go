package handlers_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// A provider message that nobody can see is kept as a row without its content.
func TestSessionEvents_AQuietMessageIsStoredShort(t *testing.T) {
	a := newApprovalEnv(t)
	at := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	raw := func(n int) json.RawMessage { return json.RawMessage(`{"item":"` + strings.Repeat("x", n) + `"}`) }
	batch := proto.SessionBatch{LastSeq: 2, Events: []agent.Event{
		{Seq: 1, Time: at, Kind: agent.EventOther, Raw: raw(2048)},
		{Seq: 2, Time: at, Kind: agent.EventOther, Raw: raw(40 << 10)},
	}}
	require.EqualValues(t, 2, a.postBatch(t, a.token, "1", batch, http.StatusOK))
	require.Len(t, a.rows, 2)
	for i, row := range a.rows {
		require.Less(t, len(row.Payload), 200)
		require.False(t, row.Truncated)
		var fields map[string]any
		require.NoError(t, json.Unmarshal([]byte(row.Payload), &fields))
		require.ElementsMatch(t, []string{"seq", "time", "kind"}, keys(fields))
		require.EqualValues(t, i+1, fields["seq"])
		require.Equal(t, at.Format(time.RFC3339Nano), fields["time"])
	}
}

func keys(m map[string]any) (out []string) {
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestSessionEvents_WhatCanBeSeenIsStoredWhole(t *testing.T) {
	a := newApprovalEnv(t)
	raw := json.RawMessage(`{"item":"kept"}`)
	events := []agent.Event{
		{Seq: 1, Kind: agent.EventOther, Err: "history gap", Raw: raw},
		{Seq: 2, Kind: agent.EventOther, Text: " ", Raw: raw},
		{Seq: 3, Kind: agent.EventText, Text: "an answer", Raw: raw},
		{Seq: 4, Kind: agent.EventToolUse, Tool: &agent.ToolCall{ID: "t1", Name: "Bash"}, Raw: raw},
		{Seq: 5, Kind: agent.EventToolResult, Tool: &agent.ToolCall{ID: "t1", Output: "done"}, Raw: raw},
		{Seq: 6, Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{}, Raw: raw},
	}
	require.EqualValues(t, 6, a.postBatch(t, a.token, "1", proto.SessionBatch{LastSeq: 6, Events: events}, http.StatusOK))
	require.Len(t, a.rows, 6)
	for i := range events {
		whole, err := json.Marshal(&events[i])
		require.NoError(t, err)
		require.JSONEq(t, string(whole), a.rows[i].Payload, "event %d", i+1)
	}
}
