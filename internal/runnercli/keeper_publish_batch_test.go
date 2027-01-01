package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// batchHub keeps what each request held. lose drops the answer of one, more is what it
// says it has stored beyond a request.
type batchHub struct {
	got  []proto.SessionBatch
	lose bool
	more int64
}

func (h *batchHub) publisher(t *testing.T) *KeeperPublisher {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b proto.SessionBatch
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&b))
		h.got = append(h.got, b)
		if h.lose {
			h.lose = false
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		assert.NoError(t, json.NewEncoder(w).Encode(proto.SessionAck{Confirmed: b.LastSeq + h.more}))
	}))
	t.Cleanup(srv.Close)
	return &KeeperPublisher{hub: NewClient(srv.URL, "paired"), run: limitedRun, session: "a", epoch: 7,
		commit: func(context.Context, string, int64) error { return nil }}
}

func (h *batchHub) seqs() (out [][2]int64) {
	for _, b := range h.got {
		out = append(out, [2]int64{b.Events[0].Seq, b.LastSeq})
	}
	return out
}

func numbered(n int, kind agent.EventKind) []agent.Event {
	out := make([]agent.Event, n)
	for i := range out {
		out[i] = agent.Event{Seq: int64(i + 1), Kind: kind, Source: &agent.Source{Keeper: "k", Seq: int64(i + 1)}}
	}
	return out
}

func TestPublishAll_ALostAckSendsTheSameBatchAndCountsUsageOnce(t *testing.T) {
	h := &batchHub{lose: true}
	p := h.publisher(t)
	p.usage = func(context.Context) (codexTurn, error) {
		return codexTurn{models: []model.StepModel{{Model: "m", In: 10}}}, nil
	}
	events := append(numbered(2, agent.EventText), agent.Event{Seq: 3, Kind: agent.EventTurnEnd})
	require.Error(t, p.PublishAll(t.Context(), events))
	assert.Zero(t, p.confirmed)
	require.NoError(t, p.PublishAll(t.Context(), events))
	require.NoError(t, p.PublishAll(t.Context(), events)) // all confirmed: nothing to send
	assert.Equal(t, [][2]int64{{1, 3}, {1, 3}}, h.seqs())
	assert.Equal(t, []model.StepModel{{Model: "m", In: 10}}, p.counted)
}

func TestPublishAll_AFailedCommitKeepsTheCursor(t *testing.T) {
	h := &batchHub{}
	p := h.publisher(t)
	var committed []int64
	fail := true
	p.commit = func(_ context.Context, _ string, seq int64) error {
		if seq == 2 && fail {
			fail = false
			return errors.New("disk full")
		}
		committed = append(committed, seq)
		return nil
	}
	require.Error(t, p.PublishAll(t.Context(), numbered(3, agent.EventText)))
	assert.EqualValues(t, 1, p.confirmed)
	require.NoError(t, p.PublishAll(t.Context(), numbered(3, agent.EventText)))
	assert.Equal(t, [][2]int64{{1, 3}, {2, 3}}, h.seqs())
	assert.Equal(t, []int64{1, 2, 3}, committed)
}

// After a failed commit the hub has the whole batch: a shorter one is confirmed with a
// later event. No answer past what was sent is believed.
func TestPublishAll_TheHubMayBeAheadOnlyByWhatWasSent(t *testing.T) {
	h := &batchHub{lose: true}
	p := h.publisher(t)
	require.Error(t, p.PublishAll(t.Context(), numbered(3, agent.EventText)))
	h.more = 1
	require.NoError(t, p.PublishAll(t.Context(), numbered(2, agent.EventText)))
	h.more = 5
	require.ErrorContains(t, p.PublishAll(t.Context(), numbered(3, agent.EventText)), "hub confirmed")
	assert.EqualValues(t, 2, p.confirmed)
}

func TestPublishAll_ATurnEndClosesItsRequest(t *testing.T) {
	h := &batchHub{}
	p := h.publisher(t)
	events := numbered(5, agent.EventText)
	events[1].Kind, events[3].Kind = agent.EventTurnEnd, agent.EventExited
	require.NoError(t, p.PublishAll(t.Context(), events))
	assert.Equal(t, [][2]int64{{1, 2}, {3, 4}, {5, 5}}, h.seqs())
}

func TestPublishAll_SplitsAtTheHubsLimits(t *testing.T) {
	h := &batchHub{}
	p := h.publisher(t)
	require.NoError(t, p.PublishAll(t.Context(), numbered(proto.MaxSessionEvents+1, agent.EventText)))
	assert.Equal(t, [][2]int64{{1, 128}, {129, 129}}, h.seqs())

	h, events := &batchHub{}, numbered(12, agent.EventText)
	p = h.publisher(t)
	for i := range events {
		events[i].Text = strings.Repeat("x", 30<<10)
	}
	require.NoError(t, p.PublishAll(t.Context(), events))
	require.Greater(t, len(h.got), 1)
	next := int64(1)
	for _, b := range h.got {
		raw, err := json.Marshal(&b)
		require.NoError(t, err)
		assert.LessOrEqual(t, len(raw), proto.MaxSessionBatchBytes)
		for _, e := range b.Events {
			require.Equal(t, next, e.Seq)
			next++
		}
	}
	assert.EqualValues(t, 13, next)
}
