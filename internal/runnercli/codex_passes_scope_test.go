package runnercli

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A brief comes on top of the review, also after a back and whatever it says.
func TestReviewPasses_ABriefStaysInTheSearch(t *testing.T) {
	for _, earlier := range []*model.EarlierBack{nil, {SHA: "1111111111"}} {
		r := &proto.Run{TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "2222222222", ReviewEarlier: earlier, ReviewBrief: "also check retries; the code has its ok already"}
		l := newReviewPasses(filepath.Join(t.TempDir(), "review.json"), r)
		require.Contains(t, l.next(found("a"), 0.1), "Find what is broken and NOT in this list")
		require.False(t, l.Asked)
		require.Contains(t, l.next("none", 0.1), "The search is over")
		asked := codexPrompt(r)
		require.Contains(t, asked, "It takes nothing away from the review")
		require.NotContains(t, asked, "for a measurement only")
	}
}

// The code of the commit has its ok: the reviewer only measures, in either way to ask.
func TestReviewPasses_AMeasurementIsOnePass(t *testing.T) {
	for _, earlier := range []*model.EarlierBack{nil, {SHA: "1111111111"}} {
		r := &proto.Run{TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "2222222222", ReviewEarlier: earlier, ReviewBrief: "read S3", ReviewMeasure: true}
		last := newReviewPasses(filepath.Join(t.TempDir(), "review.json"), r).next(found("a"), 0.1)
		require.Contains(t, last, "The search is over")
		require.Contains(t, last, "Passes: 1: 1 new, $0.10")
		require.NotContains(t, last, checkedTable)
		require.Contains(t, codexPrompt(r), "for a measurement only")
		r.ReviewModel = "claude-sonnet-5-6"
		alone := codexPrompt(r)
		require.Contains(t, alone, "for a measurement only")
		require.NotContains(t, alone, "look again for what is broken")
		require.NotContains(t, alone, checkedTable)
		require.NotContains(t, alone, "%!")
	}
}

// The next review takes the rows that its fix did not touch from "checked", so each way
// to ask for a verdict asks for them there.
func TestVerdictPrompts_AskForTheTable(t *testing.T) {
	for name, earlier := range map[string]*model.EarlierBack{"first": nil, "after a back": {SHA: "1111111111"}} {
		require.Contains(t, passesOf(t, earlier).next("none", 0), checkedTable, name)
		for _, fix := range []string{"", "+the fix"} {
			if fix != "" && earlier == nil {
				continue
			}
			alone := codexPrompt(&proto.Run{TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "2222222222", ReviewModel: "claude-sonnet-5-6", ReviewEarlier: earlier, ReviewFix: fix})
			require.Contains(t, alone, checkedTable, name)
		}
	}
	for _, part := range []string{"one entry per row, with its cells", `failing or "checked, holds"`, "the rows that you did not recheck go there too"} {
		require.Contains(t, checkedTable, part)
	}
}

// The round decides what sends the task back, also in the last message.
func TestVerdictPrompt_NamesTheRound(t *testing.T) {
	r := &proto.Run{TaskKey: "DEMO-1", ReviewCommit: "2222222222", ReviewEarlier: &model.EarlierBack{SHA: "1111111111"}, ReviewRound: 3}
	last := newReviewPasses(filepath.Join(t.TempDir(), "review.json"), r).next("none", 0)
	require.Contains(t, last, "review number 3 of this task")
	require.Contains(t, last, laterRounds)
}
