package runnercli

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

func found(causes ...string) string {
	all := make([]finding, 0, len(causes))
	for _, c := range causes {
		all = append(all, finding{Severity: "blocker", RootCause: c, Cells: []string{"push x late: it merges"}})
	}
	raw, _ := json.Marshal(map[string]any{"findings": all})
	return "I read {the change}.\n```json\n" + string(raw) + "\n```"
}

func passesOf(t *testing.T, earlier *model.EarlierBack) *reviewPasses {
	t.Helper()
	return newReviewPasses(filepath.Join(t.TempDir(), "review.json"), &proto.Run{TaskKey: "DEMO-1", ReviewCommit: "2222222222", ReviewEarlier: earlier})
}

func TestReviewPasses_GoOnWhileTheLastOneFoundSomething(t *testing.T) {
	l := passesOf(t, nil)
	p := l.next(found("the gate trusts the event"), 0.45)
	require.Contains(t, p, `{"id":"F1","severity":"blocker","root_cause":"the gate trusts the event","cells":["push x late: it merges"]}`)
	require.Contains(t, p, "Find what is broken and NOT in this list")
	require.NotContains(t, p, "review_task")

	// A runner that restarts meanwhile goes on where it was.
	require.NoError(t, l.save())
	l, err := loadPasses(l.file)
	require.NoError(t, err)
	p = l.next(found("The gate trusts the event", "a short id"), 0.08)
	require.Contains(t, p, `"id":"F2"`)
	require.NotContains(t, p, `"id":"F3"`, "the first one was in the list")

	p = l.next("None.", 0)
	require.Contains(t, p, "Post the one verdict for DEMO-1 now, with the iamhero tool review_task")
	require.Contains(t, p, "the gate trusts the event")
	require.Contains(t, p, "a short id")
	require.Contains(t, p, `"Passes: 1: 1 new, $0.45; 2: 1 new, $0.08; 3: 0 new, price unknown"`)
	require.Contains(t, p, `Give a "scenario"`)
	require.NotContains(t, p, "%!")
	require.Contains(t, l.next("done", 0.1), "No verdict of yours for DEMO-1 was seen")
	require.Empty(t, l.next("done", 0.1), "it is reminded once")
}

func TestReviewPasses_WhenTheSearchEnds(t *testing.T) {
	for name, c := range map[string]struct {
		answers []string
		usd     float64
		want    int // the pass after which the verdict is asked
	}{
		"nothing found":                 {[]string{`{"findings":[]}`}, 0.1, 1},
		"only what was in the list":     {[]string{found("a"), found("a")}, 0.1, 2},
		"four passes":                   {[]string{found("a"), found("b"), found("c"), found("d")}, 0.1, 4},
		"the price":                     {[]string{found("a"), found("b")}, 0.75, 2},
		"an answer without a list":      {[]string{"I found a race.", "none"}, 0.1, 2},
		"other names of the fields":     {[]string{`{"findings":[{"severity":"blocker","title":"it merges"}]}`, "none"}, 0.1, 2},
		"no list at all is not nothing": {[]string{"a", "b", "c", "d"}, 0.1, 4},
	} {
		t.Run(name, func(t *testing.T) {
			l := passesOf(t, nil)
			for i, a := range c.answers {
				p := l.next(a, c.usd)
				require.Equal(t, i+1 == c.want, l.Asked, "after pass %d", i+1)
				require.NotEmpty(t, p)
			}
		})
	}
	l := passesOf(t, nil)
	require.Contains(t, l.next("I found a race.", 0), "did not end with the JSON list")
}

// The hub refuses a verdict before the last message: the search goes on after it.
func TestReviewPasses_AnEarlyVerdictChangesNothing(t *testing.T) {
	l := passesOf(t, nil)
	refused := &agent.Event{Kind: agent.EventToolResult, Tool: &agent.ToolCall{Input: json.RawMessage(`{"item":{"tool":"review_task","result":{"isError":true}}}`)}}
	require.NoError(t, l.notice(refused))
	more := l.next(found("a"), 0.1)
	require.Contains(t, more, "NOT in this list")
	require.NotContains(t, more, l.Code, "it is told when the verdict is due")
	last := l.next("none", 0.1)
	require.Contains(t, last, fmt.Sprintf(`"verdict_code": %q`, l.Code))
	require.Contains(t, last, "Passes: 1: 1 new, $0.10; 2: 0 new, $0.10")
	require.NotEmpty(t, l.Code)
}

func TestReviewPasses_AVerdictThatWasTakenEndsThem(t *testing.T) {
	result := func(tool, result string) *agent.Event {
		return &agent.Event{Kind: agent.EventToolResult, Tool: &agent.ToolCall{Input: json.RawMessage(fmt.Sprintf(`{"item":{"tool":%q,"result":%s}}`, tool, result))}}
	}
	l := passesOf(t, nil)
	require.NoError(t, l.notice(result("get_task", `{}`)))
	require.NoError(t, l.notice(result("review_task", `{"isError":true}`)))
	require.False(t, l.Posted, "it was refused")
	require.NoError(t, l.notice(result("review_task", `{"content":[]}`)))
	l, err := loadPasses(l.file)
	require.NoError(t, err)
	require.Empty(t, l.next(found("a"), 0.1))
	require.NoError(t, (*reviewPasses)(nil).notice(result("review_task", `{}`)), "a session that reviews no commit")
}

func TestReviewPasses_AFailedTurnAsksForTheVerdictOfTheOthers(t *testing.T) {
	l := passesOf(t, nil)
	failed := &agent.TurnResult{IsError: true, Text: "a limit"}
	require.Empty(t, l.after(failed, 0.1), "nothing was found yet")
	l.after(&agent.TurnResult{Text: found("a")}, 0.1)
	last := l.after(failed, 0.07)
	require.Contains(t, last, "Post the one verdict")
	require.Contains(t, last, "Passes: 1: 1 new, $0.10; 2: no list, $0.07", "it was paid for")
	require.Empty(t, l.after(failed, 0.1), "once")

	l = passesOf(t, nil)
	l.after(&agent.TurnResult{Text: found("a")}, 0.1)
	require.Contains(t, l.after(nil, 0), "2: no list, price unknown")
}

func TestReviewPasses_AfterABackStayWithTheFix(t *testing.T) {
	p := passesOf(t, &model.EarlierBack{SHA: "1111111111"}).next(found("a"), 0.1)
	require.Contains(t, p, "Stay with the earlier points and with what the fix touched")
	require.NotContains(t, p, "%!")
}

func TestVerdictPrompt_WhatSendsTheTaskBack(t *testing.T) {
	first := passesOf(t, nil).next("none", 0)
	for _, rule := range []string{nitsAlone, everyFinding, rareCase, waitsRule, answerManual} {
		require.Contains(t, first, rule)
	}
	require.NotContains(t, first, regressionOrNew, "there is no earlier point")
	later := passesOf(t, &model.EarlierBack{SHA: "1111111111"}).next("none", 0)
	require.Contains(t, later, "a fault in what the commits of this task changed in 1111111111..2222222222")
	require.Contains(t, later, regressionOrNew)
	require.NotContains(t, first+later, "%!")
}

// A session that met the usage limit goes on with the same pass after the reset. When
// the limit ends it, a further message would only fail again.
func TestReviewPasses_AUsageLimitIsNoPass(t *testing.T) {
	stop := &agent.Event{Seq: 7, Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{IsError: true}}
	for name, h := range map[string]*hostedLimit{
		"it waits":    {Seq: 7, Said: "a limit", Until: utc.Now().Add(time.Hour)},
		"it is final": {Seq: 7, Said: "a limit", Over: true},
	} {
		t.Run(name, func(t *testing.T) {
			l := passesOf(t, nil)
			require.NotEmpty(t, l.next(found("a"), 0.1))
			f := &followed{run: runA, limit: h}
			more, why, err := (&keeperPool{}).nextTurn(t.Context(), f, &hostedCodex{passes: l}, &KeeperPublisher{}, stop)
			require.NoError(t, err)
			require.False(t, more)
			require.Empty(t, why)
			require.Len(t, l.Passes, 1, "nothing was asked, and it counts as no pass")
			require.False(t, l.Asked)
		})
	}
}

// Nobody asks a Claude session again: it gets all in one message, and iamhero no code.
func TestVerdictTurn_ClaudeIsAskedOnce(t *testing.T) {
	for _, fix := range []string{"", "+the fix"} {
		r := &proto.Run{TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "2222222222", ReviewFix: fix}
		if fix != "" {
			r.ReviewEarlier = &model.EarlierBack{SHA: "1111111111"}
		}
		asked := codexPrompt(r)
		require.True(t, asksAgain(r))
		require.Contains(t, asked, listFirst)
		require.NotContains(t, asked, "Do not end your turn before")

		r.ReviewModel = "claude-sonnet-5-6"
		alone := codexPrompt(r)
		require.False(t, asksAgain(r))
		require.NotContains(t, alone, "Do not post a verdict yet")
		require.Contains(t, alone, lookAgainAlone+"Post one verdict with the iamhero tool review_task for DEMO-1")
		require.Contains(t, alone, "Do not end your turn before your verdict is posted.")
		require.Contains(t, alone, grades)
		require.Contains(t, alone, eachItsTest)
		require.NotContains(t, asked+alone, "%!")
	}
	require.False(t, asksAgain(&proto.Run{}), "a session that reviews no commit")
}

// Codex's files hold the sum of all turns; the hub adds the turns up.
func TestCodexTurn_Since(t *testing.T) {
	one := []model.StepModel{{Model: "a", In: 10, Out: 1, CacheRead: 100, USD: 0.4}}
	both := codexTurn{main: "a", models: []model.StepModel{{Model: "a", In: 15, Out: 3, CacheRead: 300, USD: 0.5}, {Model: "b", In: 1, USD: 0.1}}}
	got := both.since(one)
	require.InDelta(t, 0.2, got.usd, 1e-9)
	require.Equal(t, int64(5), got.models[0].In)
	require.Equal(t, int64(200), got.models[0].CacheRead)
	require.Equal(t, "b", got.models[1].Model)
	require.Empty(t, both.since(both.models).models, "an exit after the last turn brings nothing")
}
