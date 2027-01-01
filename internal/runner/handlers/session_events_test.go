package handlers_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"

	event "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// postBatch sends one batch as token under the epoch and returns the confirmation.
func (a *approvalEnv) postBatch(t *testing.T, token, epoch string, b proto.SessionBatch, want int) int64 {
	t.Helper()
	raw, err := json.Marshal(b)
	require.NoError(t, err)
	req := jsonReq(fmt.Sprintf(proto.PathSessionEventsFmt, a.run), string(raw), token)
	req.Header.Set(proto.LeaseHeader, epoch)
	status, reply := a.do(t, req)
	require.Equal(t, want, status, reply)
	if want != http.StatusOK {
		return 0
	}
	var ack proto.SessionAck
	require.NoError(t, json.Unmarshal([]byte(reply), &ack))
	return ack.Confirmed
}

// What of a batch goes to the store; what the store does with a replayed one is
// tested in the storage package.
func TestSessionEvents_Ingest(t *testing.T) {
	a := newApprovalEnv(t)
	other := a.pairAs(t, "alice")
	secret := "ghp_" + strings.Repeat("b", 30)
	first := proto.SessionBatch{LastSeq: 3, Events: []agent.Event{
		{Seq: 1, Kind: agent.EventStarted},
		{Seq: 2, Kind: agent.EventToolResult, Source: &agent.Source{Keeper: "K1", Seq: 40}, Tool: &agent.ToolCall{Output: secret}},
		{Seq: 3, Kind: agent.EventText, Source: &agent.Source{Keeper: "K1", Seq: 40, Part: 1}, Text: strings.Repeat("界", 12000)},
	}}
	a.postBatch(t, a.token, "1", proto.SessionBatch{Events: make([]agent.Event, proto.MaxSessionEvents+1)}, http.StatusUnprocessableEntity)
	a.postBatch(t, a.token, "1", proto.SessionBatch{LastSeq: 2, Events: first.Events}, http.StatusUnprocessableEntity)
	a.postBatch(t, a.token, "1", proto.SessionBatch{LastSeq: 1, Events: []agent.Event{{Seq: 1, Text: strings.Repeat("x", proto.MaxSessionBatchBytes)}}}, http.StatusRequestEntityTooLarge)
	a.postBatch(t, other, "1", first, http.StatusNotFound)
	a.postBatch(t, a.token, "", first, http.StatusConflict)
	a.postBatch(t, a.token, "2", first, http.StatusConflict)
	require.Empty(t, a.rows, "nothing reached the store")

	require.EqualValues(t, 3, a.postBatch(t, a.token, "1", first, http.StatusOK))
	require.Len(t, a.rows, 3)
	require.Equal(t, model.SessionRange{First: 1, Last: 3}, a.spans[0])
	require.NotContains(t, a.rows[1].Payload, secret)
	require.Contains(t, a.rows[1].Payload, event.Redacted)
	require.True(t, a.rows[2].Truncated)
	require.LessOrEqual(t, len(a.rows[2].Payload), proto.MaxSessionEventBytes)
	require.True(t, strings.HasSuffix(a.rows[2].Payload, "…[truncated]"))

	// A source repeated within one batch goes once; its key is that of the line
	// in the keeper's journal, whatever the host offset.
	second := proto.SessionBatch{LastSeq: 6, Events: []agent.Event{
		{Seq: 4, Source: &agent.Source{Keeper: "K1", Seq: 40}},
		{Seq: 5, Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{CostUSD: 0.5}, Source: &agent.Source{Keeper: "K2", Seq: 40}},
		{Seq: 6, Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{CostUSD: 0.5}, Source: &agent.Source{Keeper: "K2", Seq: 40}},
	}}
	require.EqualValues(t, 6, a.postBatch(t, a.token, "1", second, http.StatusOK))
	require.Len(t, a.rows, 5)
	require.Equal(t, a.rows[1].Key, a.rows[3].Key, "a replayed line")
	require.NotEqual(t, a.rows[1].Key, a.rows[4].Key, "the same line of another keeper")
	require.Equal(t, []int64{4, 5}, []int64{a.rows[3].Seq, a.rows[4].Seq})
	require.InDelta(t, 0.5, a.rows[4].Cost, 1e-9)
}
