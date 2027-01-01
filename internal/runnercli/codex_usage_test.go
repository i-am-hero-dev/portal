package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zaptest"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// used is one request in a Codex file; cached tokens are part of in.
func used(id, name string, in, cached, out int) string {
	return fmt.Sprintf(`{"timestamp":"2026-12-01T10:00:00.000Z","type":"token_usage_record","payload":{"response_id":%q,"model":%q,"usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d,"total_tokens":%d}}}`, id, name, in, cached, out, in+out)
}

const (
	turnBegun   = `{"timestamp":"2026-12-01T10:00:00.000Z","type":"event_msg","payload":{"type":"task_started"}}`
	turnDone    = `{"timestamp":"2026-12-01T10:00:01.000Z","type":"event_msg","payload":{"type":"task_complete"}}`
	turnStopped = `{"timestamp":"2026-12-01T10:00:01.000Z","type":"event_msg","payload":{"type":"turn_aborted"}}`
)

func codexFile(t *testing.T, dir, thread, session string, lines ...string) string {
	t.Helper()
	path := filepath.Join(dir, "rollout-"+thread+".jsonl")
	first := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"session_id":%q}}`, thread, session)
	require.NoError(t, os.WriteFile(path, []byte(first+"\n"+strings.Join(lines, "\n")+"\n"), 0o600))
	return path
}

func TestReadCodexTurn(t *testing.T) {
	t.Parallel()
	const sol, luna, reviewer = "gpt-6.2-sol", "gpt-6-luna", "codex-auto-review"
	for name, c := range map[string]struct {
		lines, child []string
		usd          float64
		models       int
		partial      bool
	}{
		// sol: 2 USD in, 0.10 cached, 10 out per million.
		"priced per request":       {[]string{used("1", sol, 200_000, 100_000, 10_000), used("2", sol, 200_000, 0, 0), turnDone}, nil, 0.2 + 0.01 + 0.1 + 0.4, 1, false},
		"a long prompt costs more": {[]string{used("1", sol, 300_000, 0, 10_000), turnDone}, nil, 1.2 + 0.15, 1, false},
		"with a subagent":          {[]string{used("1", sol, 100_000, 0, 0), turnDone}, []string{used("2", luna, 100_000, 0, 0)}, 0.2 + 0.01, 2, false},
		"a model without a price":  {[]string{used("1", sol, 100_000, 0, 0), turnDone}, []string{used("2", reviewer, 9, 0, 9)}, 0.2, 2, true},
		"no price at all":          {[]string{used("1", reviewer, 9, 0, 9), turnDone}, nil, 0, 1, true},
		"a subagent still works":   {[]string{used("1", sol, 100_000, 0, 0), turnDone}, []string{turnBegun, used("2", luna, 100_000, 0, 0)}, 0.21, 2, true},
		"a subagent was stopped":   {[]string{used("1", sol, 100_000, 0, 0), turnDone}, []string{turnBegun, turnStopped}, 0.2, 1, true},
		"stopped by a person":      {[]string{used("1", sol, 100_000, 0, 0), turnStopped}, nil, 0.2, 1, true},
		"its end is not written":   {[]string{used("1", sol, 100_000, 0, 0)}, nil, 0.2, 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			codexFile(t, dir, "a", "a", c.lines...)
			codexFile(t, dir, "other", "other", used("x", sol, 1_000_000, 0, 0), turnDone)
			if c.child != nil {
				codexFile(t, dir, "sub", "a", c.child...)
			}
			got, err := readCodexTurn(t.Context(), dir, "a", 60*time.Millisecond)
			require.NoError(t, err)
			require.InDelta(t, c.usd, got.usd, 1e-9)
			require.Len(t, got.models, c.models)
			require.Equal(t, c.partial, got.partial)
		})
	}
	_, err := readCodexTurn(t.Context(), t.TempDir(), "a", time.Millisecond)
	require.Error(t, err, "no file: unknown, not zero")
}

// Codex reports the end of a turn before its file has the last numbers.
func TestReadCodexTurn_WaitsForTheEnd(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := codexFile(t, dir, "a", "a", used("1", "gpt-6.2-sol", 100_000, 0, 0))
	go func() {
		time.Sleep(100 * time.Millisecond)
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err == nil {
			_, err = f.WriteString(used("2", "gpt-6.2-sol", 100_000, 0, 0) + "\n" + turnDone + "\n")
			err = errors.Join(err, f.Close())
		}
		if err != nil {
			t.Error(err)
		}
	}()
	got, err := readCodexTurn(t.Context(), dir, "a", 10*time.Second)
	require.NoError(t, err)
	require.InDelta(t, 0.4, got.usd, 1e-9)
	require.False(t, got.partial)
}

func TestKeeperPublisher_SendsTheUsageOfACodexTurnOnce(t *testing.T) {
	var got []proto.SessionBatch
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b proto.SessionBatch
		if json.NewDecoder(r.Body).Decode(&b) != nil {
			t.Error("bad batch")
		}
		got = append(got, b)
		_, _ = fmt.Fprintf(w, `{"confirmed":%d}`, b.LastSeq)
	}))
	defer srv.Close()
	turn := codexTurn{models: []model.StepModel{{Model: "gpt-6.2-sol", In: 5, USD: 0.5}}, usd: 0.5, main: "gpt-6.2-sol", partial: true}
	fail := true
	p := &KeeperPublisher{hub: NewClient(srv.URL, "t"), run: "r", epoch: 1, log: zaptest.NewLogger(t), usage: func(context.Context) (codexTurn, error) {
		if fail {
			return codexTurn{}, errors.New("not readable")
		}
		return turn, nil
	}}
	send := func(e agent.Event) proto.SessionBatch {
		t.Helper()
		require.NoError(t, p.Publish(t.Context(), &e))
		return got[len(got)-1]
	}
	require.Empty(t, send(agent.Event{Seq: 1, Kind: agent.EventText, Text: "x"}).Usage)
	b := send(agent.Event{Seq: 2, Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{Text: "done"}})
	require.Empty(t, b.Usage, "the event is delivered without its price")
	fail = false
	logged := agent.Event{Seq: 3, Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{Text: "done"}}
	b = send(logged)
	require.Equal(t, turn.models, b.Usage)
	require.True(t, b.CostPartial)
	require.InDelta(t, 0.5, b.Events[0].Turn.CostUSD, 1e-9)
	require.Equal(t, "gpt-6.2-sol", b.Events[0].Turn.Model)
	require.Zero(t, logged.Turn.CostUSD, "the host's own event is not changed")
	require.Empty(t, send(agent.Event{Seq: 4, Kind: agent.EventExited}).Usage)
}
