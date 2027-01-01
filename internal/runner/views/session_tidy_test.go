package views

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/a-h/templ"
	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/markdown"
)

func storedRows(t *testing.T, events ...agent.Event) []model.SessionEvent {
	t.Helper()
	rows := make([]model.SessionEvent, len(events))
	for i := range events {
		raw, err := json.Marshal(events[i])
		require.NoError(t, err)
		rows[i] = model.SessionEvent{Seq: int64(i + 1), Payload: string(raw)}
	}
	return rows
}

func rendered(c templ.Component) string {
	var b strings.Builder
	if err := c.Render(context.Background(), &b); err != nil {
		return err.Error()
	}
	return b.String()
}

func said(text string) agent.Event { return agent.Event{Kind: agent.EventText, Text: text} }

func turnEnd(text string) agent.Event {
	return agent.Event{Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{Text: text}}
}

func labels(d *SessionData) (out []string) {
	for i := range d.Events {
		out = append(out, d.Events[i].Label+": "+d.Events[i].Text)
	}
	return out
}

func TestSessionTidy(t *testing.T) {
	stop := agent.Event{Kind: agent.EventStopped, Text: "stop"}
	exit := agent.Event{Kind: agent.EventExited}
	for name, c := range map[string]struct {
		state  string
		events []agent.Event
		want   []string
		answer string
	}{
		"one row for the answer and one for the end": {
			model.RunCleaned, []agent.Event{said("looking"), said("All done.\n"), turnEnd("All done."), stop, exit},
			[]string{"ended (stopped): ", "turn end: All done.", "◆ agent: looking"}, "All done.",
		},
		"another text stays":              {model.RunCleaned, []agent.Event{said("A"), turnEnd("B")}, []string{"turn end: B", "◆ agent: A"}, "B"},
		"the text of the turn before too": {model.RunCleaned, []agent.Event{said("A"), turnEnd("A"), turnEnd("A")}, []string{"turn end: A", "turn end: A"}, "A"},
		"a turn that ends without a text": {model.RunCleaned, []agent.Event{said("A"), turnEnd("")}, []string{"turn end: ", "◆ agent: A"}, "A"},
		"no answer while it works":        {model.RunRunning, []agent.Event{turnEnd("A")}, []string{"turn end: A"}, ""},
		"stopped in the next turn":        {model.RunCleaned, []agent.Event{turnEnd("A"), said("B"), exit}, []string{"exited: ", "◆ agent: B", "turn end: A"}, ""},
		"the stop of an earlier process":  {model.RunCleaned, []agent.Event{stop, {Kind: agent.EventStarted}, exit}, []string{"exited: ", "started: ", "stopped: stop"}, ""},
		"a failed turn borrows no answer": {
			model.RunFailed, []agent.Event{said("Let me check."), {Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{IsError: true}}},
			[]string{"turn end: ", "◆ agent: Let me check."}, "The last turn ended with an error and gave no answer.",
		},
		"a next turn that never answered":  {model.RunFailed, []agent.Event{turnEnd("A"), {Kind: agent.EventSent, Text: "more"}, exit}, []string{"exited: ", "sent: more", "turn end: A"}, ""},
		"an error does not break the text": {model.RunFailed, []agent.Event{{Kind: agent.EventTurnEnd, Err: "boom", Turn: &agent.TurnResult{Text: "```\nx\n```"}}}, []string{"turn end: ```\nx\n```\n\nboom"}, "```\nx\n```\n\nboom"},
		"an answer of an earlier process": {
			model.RunCleaned, []agent.Event{said("old"), exit, {Kind: agent.EventStarted}, {Kind: agent.EventSent, Text: "new"}, turnEnd("")},
			[]string{"turn end: ", "sent: new", "started: ", "exited: ", "◆ agent: old"}, "",
		},
		"the same words in an earlier process": {
			model.RunCleaned, []agent.Event{said("OK"), exit, {Kind: agent.EventStarted}, turnEnd("OK")},
			[]string{"turn end: OK", "started: ", "exited: ", "◆ agent: OK"}, "OK",
		},
		"a text from before the last request": {
			model.RunCleaned, []agent.Event{said("OK"), {Kind: agent.EventSent, Text: "new"}, turnEnd("OK"), said("B"), {Kind: agent.EventSent, Text: "newer"}, turnEnd("")},
			[]string{"turn end: ", "sent: newer", "◆ agent: B", "turn end: OK", "sent: new", "◆ agent: OK"}, "",
		},
		"a crash keeps its error": {model.RunFailed, []agent.Event{{Kind: agent.EventExited, Err: "exit code 137"}}, []string{"exited: exit code 137"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			d := StoredSession(&model.Run{ID: bson.NewObjectID(), State: c.state}, storedRows(t, c.events...), agent.Capabilities{}, false)
			require.Equal(t, c.want, labels(&d))
			if c.answer == "" {
				require.Nil(t, d.Answer)
				require.Empty(t, d.AnswerVersion())
				return
			}
			require.Equal(t, c.answer, d.Answer.Text)
		})
	}
}

// The gap before a row that is not shown any more is still told.
func TestSessionTidy_KeepsTheGapOfAHiddenRow(t *testing.T) {
	rows := storedRows(t, said("before"), said("A"), turnEnd("A"))
	rows[1].Seq, rows[2].Seq = 5, 6
	d := StoredSession(&model.Run{ID: bson.NewObjectID(), State: model.RunCleaned}, rows, agent.Capabilities{}, false)
	d.Window(model.SessionPage{Rows: rows, Start: 1, Cursor: 6, Missing: map[int64][]model.MissingEvents{5: {{First: 2, Last: 4}}}})
	require.Contains(t, rendered(SessionPage(d)), "Events #2–#4 not received")
}

// The page got the message folded before the turn ended: the row comes again.
func TestSessionTidy_AnAnswerOpensOnAnOpenPage(t *testing.T) {
	answer := numbered(40)
	d := StoredSession(&model.Run{ID: bson.NewObjectID(), State: model.RunRunning}, storedRows(t, said(answer), turnEnd("")), agent.Capabilities{}, false)
	d.After, d.From = 1, 1
	require.Contains(t, rendered(SessionUpdate(d)), "line 40")
	d.After = 2
	require.NotContains(t, rendered(SessionUpdate(d)), "line 40")
}

func numbered(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "- line %d\n", i+1)
	}
	return b.String()
}

func TestSessionFold(t *testing.T) {
	fold := func(l sessionLine) sessionLine {
		l.Markdown = true
		l.fold()
		return l
	}
	for text, long := range map[string]bool{
		numbered(6):               false, // a short answer needs no click
		numbered(18):              false, // nor do a few lines more
		numbered(19):              true,
		strings.Repeat("a", 1500): false,
		strings.Repeat("界", 1501): true,
	} {
		l := fold(sessionLine{Text: text})
		require.Equal(t, long, l.Long)
		require.Equal(t, strings.TrimRight(text, "\n"), l.Text)
	}
	require.False(t, fold(sessionLine{Text: numbered(55), Whole: true}).Long, "the answer of the run")
}

// A folded text is one piece of HTML: a table, a list or a quote around the fold
// looks as it does in a text that is not folded.
func TestSessionFold_CutsNothingInTwo(t *testing.T) {
	long := strings.Repeat("word ", 400)
	for _, text := range []string{
		"> ```\n> > " + long + "\n> ```\n> after",
		numbered(13) + "\n| a | b |\n|---|---|\n" + strings.Repeat("| 1 | 2 |\n", 20),
		"- ```\n  x := 1\n  ```\n\n" + numbered(30),
	} {
		want, err := markdown.RenderToHTML(text, markdown.ForLog)
		require.NoError(t, err)
		l := sessionLine{ID: "row", Text: text, Markdown: true}
		l.fold()
		require.True(t, l.Long)
		require.Contains(t, rendered(sessionText(&l)), strings.TrimSpace(string(want)))
	}
}

func TestSessionPage_AnswerIsMarkdownOnTopAndInTheRow(t *testing.T) {
	answer := "# Report\n\n- **Hand-outs:** DEMO-7 to <alice>\n\n" + numbered(40)
	d := StoredSession(&model.Run{ID: bson.NewObjectID(), TaskKey: "DEMO-1", State: model.RunCleaned}, storedRows(t, said(answer), turnEnd(answer)), agent.Capabilities{}, false)
	out := rendered(SessionPage(d))
	require.Equal(t, 2, strings.Count(out, "<strong>Hand-outs:</strong>"), "on top and in its row, once each")
	require.Equal(t, 2, strings.Count(out, "line 40"))
	require.Contains(t, out, "&lt;alice&gt;")
	require.NotContains(t, out, `-more"`)
	require.Equal(t, 1, strings.Count(out, "<h1"))
	require.Less(t, strings.Index(out, "Final answer"), strings.Index(out, `id="runner-session-cost"`))
	d.SameAnswer = true
	require.NotContains(t, rendered(SessionUpdate(d)), "runner-session-answer-h")
}

func BenchmarkSessionPage_LongAnswers(b *testing.B) {
	raw, err := json.Marshal(said(strings.Repeat("- **Built** `x` for DEMO-7 and [more](https://example.com)\n", 340)))
	if err != nil {
		b.Fatal(err)
	}
	rows := make([]model.SessionEvent, 50)
	for i := range rows {
		rows[i] = model.SessionEvent{Seq: int64(i + 1), Payload: string(raw)}
	}
	for b.Loop() {
		rendered(SessionPage(StoredSession(&model.Run{State: model.RunRunning}, rows, agent.Capabilities{}, false)))
	}
}
