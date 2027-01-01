package service

import (
	"encoding/json"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

func lineRow(t *testing.T, seq int64, e *agent.Event) model.SessionEvent {
	t.Helper()
	raw, err := json.Marshal(e)
	require.NoError(t, err)
	return model.SessionEvent{Seq: seq, Key: string(rune('a' + seq)), Kind: string(e.Kind), Payload: string(raw)}
}

func texts(t *testing.T, rows []model.SessionEvent) (out []string) {
	t.Helper()
	for i := range rows {
		var e agent.Event
		require.NoError(t, json.Unmarshal([]byte(rows[i].Payload), &e))
		out = append(out, string(e.Kind)+":"+e.Text+e.Err)
	}
	return out
}

// A quiet row has no line, whether it was stored short or, before that, whole.
func TestJoinLines_QuietRowsStoredShortAndWhole(t *testing.T) {
	text := func(s string) *agent.Event { return &agent.Event{Kind: agent.EventText, Text: s} }
	whole := &agent.Event{Kind: agent.EventOther, Raw: json.RawMessage(`{"item":"kept"}`)}
	p := &model.SessionPage{}
	for i, e := range []*agent.Event{text("one"), whole, {Seq: 3, Kind: agent.EventOther}, text("two")} {
		p.Rows = append(p.Rows, lineRow(t, int64(i+1), e))
	}
	require.NoError(t, joinLines(&model.Run{Mode: model.ModeAuto, Pipeline: model.CodexPipeline}, p))
	require.Equal(t, []string{"text:one", "text:two"}, texts(t, p.Rows))
	require.Empty(t, p.Missing)
}

func TestJoinLines(t *testing.T) {
	text := func(s string) *agent.Event { return &agent.Event{Kind: agent.EventText, Text: s} }
	quiet := &agent.Event{Kind: agent.EventOther}
	codex := &model.Run{Mode: model.ModeAuto, Pipeline: model.CodexPipeline}
	page := func(events ...*agent.Event) *model.SessionPage {
		p := &model.SessionPage{}
		for i, e := range events {
			p.Rows = append(p.Rows, lineRow(t, int64(i+1), e))
		}
		return p
	}

	p := page(text("one "), text("answer"), quiet, quiet, text("an"), text("other"))
	require.NoError(t, joinLines(codex, p))
	require.Equal(t, []string{"text:one answer", "text:another"}, texts(t, p.Rows), "a quiet event ends a message and has no line")
	require.Equal(t, []int64{2, 6}, []int64{p.Rows[0].Seq, p.Rows[1].Seq}, "a line that grew is newer than the page's cursor")
	require.Equal(t, "b", p.Rows[0].Key, "the key of the first piece")

	p = page(text("one"), text("two"))
	require.NoError(t, joinLines(&model.Run{Mode: model.ModeAuto, Pipeline: model.SessionPipeline}, p))
	require.Equal(t, []string{"text:one", "text:two"}, texts(t, p.Rows), "Claude sends whole messages")

	p = page(text("one"), &agent.Event{Kind: agent.EventOther, Err: "history gap"}, text("two"))
	require.NoError(t, joinLines(codex, p))
	require.Equal(t, []string{"text:one", "other:history gap", "text:two"}, texts(t, p.Rows), "an error is shown")

	hole := []model.MissingEvents{{First: 90, Last: 91}}
	p = page(text("one"), text("two"), text("three"))
	p.Missing = map[int64][]model.MissingEvents{2: hole}
	require.NoError(t, joinLines(codex, p))
	require.Equal(t, []string{"text:one", "text:twothree"}, texts(t, p.Rows), "text with a hole is not one message")
	require.Equal(t, map[int64][]model.MissingEvents{3: hole}, p.Missing)

	p = page(text("tail"), text(" end"), quiet, text("ne"), text("xt"))
	p.Cut = true
	require.NoError(t, joinLines(codex, p))
	require.Equal(t, []string{"text:next"}, texts(t, p.Rows), "half a message is left out")
	p = page(text("the beginning"), text("newest"))
	p.Rows[1].Skipped = true
	require.NoError(t, joinLines(codex, p))
	require.Equal(t, []string{"text:the beginning …"}, texts(t, p.Rows), "a very long message keeps its beginning")
	require.EqualValues(t, 2, p.Rows[0].Seq)
}

func TestJoinLines_SecretInTwoPieces(t *testing.T) {
	codex := &model.Run{Mode: model.ModeAuto, Pipeline: model.CodexPipeline}
	secret := "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789"
	p := &model.SessionPage{Rows: []model.SessionEvent{
		lineRow(t, 1, &agent.Event{Kind: agent.EventText, Text: "the token is " + secret[:9]}),
		lineRow(t, 2, &agent.Event{Kind: agent.EventText, Text: secret[9:] + " ok"}),
	}}
	require.NoError(t, joinLines(codex, p))
	require.NotContains(t, p.Rows[0].Payload, secret)
	require.Contains(t, p.Rows[0].Payload, "the token is")
}
