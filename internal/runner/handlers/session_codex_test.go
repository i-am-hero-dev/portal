package handlers_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/dockertool"
)

var sessionLine = regexp.MustCompile(`<li id="(row-[^"]+)" class="t-ev" data-seq="(\d+)"`)

// newCodexEnv is a session whose answers come word by word. How much of the log
// one page reads is the store's part, tested in the storage package.
func newCodexEnv(t *testing.T) *approvalEnv {
	t.Helper()
	a := newApprovalEnv(t)
	a.set(t, bson.E{Key: "mode", Value: model.ModeAuto}, bson.E{Key: "pipeline", Value: model.CodexPipeline})
	return a
}

func words(n int) (out []agent.Event) {
	for i := range n {
		out = append(out, agent.Event{Kind: agent.EventText, Text: fmt.Sprintf("w%d ", i)})
	}
	return out
}

// Codex sends its answer word by word; the page shows it as one line.
func TestCodexSession_AnswerInPiecesIsOneLine(t *testing.T) {
	a := newCodexEnv(t)
	quiet := agent.Event{Kind: agent.EventOther}
	a.post(t, agent.Event{Kind: agent.EventStarted}, quiet, agent.Event{Kind: agent.EventGoal, Err: "unsupported"}, agent.Event{Kind: agent.EventSent, Text: "what is the plan"}, quiet, quiet)
	a.post(t, words(200)...)
	page := a.page(t)
	rows := sessionLine.FindAllStringSubmatch(page, -1)
	require.Equal(t, 4, len(rows), "started, goal, sent and one answer")
	require.Contains(t, page, "what is the plan")
	require.Contains(t, page, "w198 w199")
	require.NotContains(t, page, "<b class=\"\">other</b>")
	require.NotContains(t, page, "unsupported")

	before := a.seq
	a.post(t, agent.Event{Kind: agent.EventText, Text: "grown"})
	frag := a.update(t, fmt.Sprintf("?v=3&after=%d", before))
	grown := sessionLine.FindAllStringSubmatch(frag, -1)
	require.Len(t, grown, 1, "only the answer is redrawn")
	require.Equal(t, rows[0][1], grown[0][1], "and it is the same line")
	require.Contains(t, frag, "w199 grown")
	require.Equal(t, 3, strings.Count(frag, `hx-preserve="true"`))

	for range 20 {
		a.post(t, quiet, quiet)
		a.post(t, words(200)...)
	}
	var budget string
	dockertool.WithinBudget(t, 80*time.Millisecond, func() { budget = a.page(t) })
	require.Len(t, sessionLine.FindAllString(budget, -1), 24, "started, goal, sent and 21 answers")
	require.Equal(t, 21, strings.Count(budget, "w0 w1"), "no answer without its beginning")
}

func TestCodexSession_AnswerKeepsItsLine(t *testing.T) {
	a := newCodexEnv(t)
	a.post(t, append([]agent.Event{{Kind: agent.EventStarted}, {Kind: agent.EventSent, Text: "what is the plan"}, {Kind: agent.EventText, Text: "THE BEGINNING "}}, words(490)...)...)
	id := sessionLine.FindStringSubmatch(a.page(t))[1]
	after := a.seq
	a.post(t, words(5)...)
	rows := sessionLine.FindAllStringSubmatch(a.page(t), -1)
	require.Len(t, rows, 3)
	require.Equal(t, id, rows[0][1])
	require.Equal(t, fmt.Sprint(a.seq), rows[0][2])
	redrawn := sessionLine.FindAllStringSubmatch(a.update(t, fmt.Sprintf("?v=3&after=%d&from=2", after)), -1)
	require.Len(t, redrawn, 2, "the answer, and the line that the open page does not have")
	require.Equal(t, id, redrawn[0][1])

	a.post(t, agent.Event{Kind: agent.EventOther}, agent.Event{Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{Text: "done"}})
	rows = sessionLine.FindAllStringSubmatch(a.page(t), -1)
	require.Len(t, rows, 4)
	require.Equal(t, id, rows[1][1], "the answer stays when something follows it")
}
