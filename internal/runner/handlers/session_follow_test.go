package handlers_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/live"
	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
)

// textRows are the stored lines from..to, one text event each.
func textRows(t *testing.T, from, to int64) (rows []model.SessionEvent) {
	t.Helper()
	for i := from; i <= to; i++ {
		raw, err := json.Marshal(agent.Event{Seq: i, Kind: agent.EventText, Text: fmt.Sprintf("message-%03d", i)})
		require.NoError(t, err)
		rows = append(rows, model.SessionEvent{Kind: string(agent.EventText), Seq: i, Key: fmt.Sprint(i), Payload: string(raw)})
	}
	return rows
}

func TestSessionFollow_AStoredBatchIsAnnounced(t *testing.T) {
	hub := live.NewHub(0, 0, zap.NewNop())
	sub, err := hub.Subscribe("alice")
	require.NoError(t, err)
	defer sub.Close()
	a := newApprovalEnv(t, func(h *handlers.Handler, m *approvalEnv) {
		h.SetSessionEvents(service.SessionEvents{Runs: lastRuns, Store: m.publish, Notify: hub})
	})
	a.post(t, agent.Event{Kind: agent.EventText, Text: "working"})
	select {
	case msg := <-sub.C:
		require.Equal(t, live.Message{Event: live.EventSessionChanged, Data: a.stored(t).TaskID.Hex()}, msg)
	default:
		t.Fatal("missing publication notification")
	}
}

// What the page shows of each answer of the store: which lines it has, how far
// it got and what is missing.
func TestSessionFollow(t *testing.T) {
	a := newApprovalEnv(t)
	a.history = &model.SessionPage{Rows: textRows(t, 1, 1), Cursor: 1, Start: 1}
	initial := a.page(t)
	require.Contains(t, initial, `data-version="3" data-cursor="1"`)
	require.NotContains(t, initial, "History gap")

	for _, c := range []struct {
		after, end int64
		more       bool
	}{{1, 51, true}, {101, 111, false}, {111, 111, false}} {
		var rows []model.SessionEvent
		if c.end > c.after {
			rows = textRows(t, c.after+1, c.end)
		}
		a.history = &model.SessionPage{Rows: rows, Cursor: c.end, Start: 1, More: c.more}
		frag := a.update(t, fmt.Sprintf("?v=3&after=%d", c.after))
		require.Contains(t, frag, fmt.Sprintf(`data-cursor="%d"`, c.end))
		require.Equal(t, c.more, strings.Contains(frag, "Catching up"))
		require.NotContains(t, frag, "History gap")
		require.Equal(t, len(rows), strings.Count(frag, `data-seq="`))
		prev := -1
		for seq := c.end; seq > c.after; seq-- {
			text := fmt.Sprintf("message-%03d", seq)
			require.Equal(t, 1, strings.Count(frag, text))
			pos := strings.Index(frag, text)
			require.Greater(t, pos, prev, "newest first")
			prev = pos
		}
	}
	for who, want := range map[string]struct {
		query string
		code  int
	}{"bob": {"?v=3&after=1", http.StatusNotFound}, "alice": {"?v=3&after=-1", http.StatusBadRequest}} {
		req := formReq(http.MethodGet, "/runner-sessions/"+a.run+want.query, nil, who)
		req.Header.Set("HX-Target", "runner-session")
		code, _ := a.do(t, req)
		require.Equal(t, want.code, code, who)
	}

	a.history = &model.SessionPage{Rows: textRows(t, 2, 10), Cursor: 10, Start: 2, Expired: true}
	gap := a.page(t)
	require.Contains(t, gap, "History gap")
	require.Contains(t, gap, "History before #2 expired.")
	require.Greater(t, strings.Index(gap, "History gap"), strings.LastIndex(gap, "data-seq="))

	hole := append(textRows(t, 160, 161), textRows(t, 163, 163)...)
	a.history = &model.SessionPage{Rows: hole, Cursor: 163, Start: 1, Missing: map[int64][]model.MissingEvents{163: {{First: 162, Last: 162}}}}
	page := a.page(t)
	require.Contains(t, page, "Event #162 not received")
	require.Less(t, strings.Index(page, "message-163"), strings.Index(page, "History gap"))
	require.Less(t, strings.Index(page, "History gap"), strings.Index(page, "message-161"))
	require.Contains(t, a.update(t, "?v=3&after=160"), "History gap")

	a.history = &model.SessionPage{Cursor: 163, Expired: true}
	expired := a.page(t)
	require.Contains(t, expired, "History gap")
	require.Contains(t, expired, `data-cursor="163"`)
	require.NotContains(t, expired, "message-111")
}
