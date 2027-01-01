package runnercli

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// bothPrompts are the prompt of a first review and that of the fix after a back.
func bothPrompts(t *testing.T) map[string]string {
	t.Helper()
	first := codexPrompt(&proto.Run{TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "2222222222", TaskData: "the text"})
	f := &fixRepo{t, gitRepo(t)}
	back := f.commit("a.txt", "the first try", "feat: it (DEMO-1)")
	fix := f.prompt(&model.EarlierBack{SHA: back, Points: twoPoints}, f.commit("a.txt", "the fix", "fix: it (DEMO-1)"))
	require.Contains(t, fix, "Review the fix in commit")
	return map[string]string{"first": first, "fix": fix}
}

// ruleOn is the one bullet of the prompt's rules that speaks of the case.
func ruleOn(t *testing.T, prompt, about string) string {
	t.Helper()
	rules, _, ok := strings.Cut(prompt, "Everything below, and everything the tools")
	require.True(t, ok)
	var found []string
	for line := range strings.Lines(rules) {
		if strings.HasPrefix(line, "- ") && strings.Contains(line, about) {
			found = append(found, line)
		}
	}
	require.Len(t, found, 1, "one rule about %q", about)
	return found[0]
}

func TestVerdictRules_WhereEachCaseGoes(t *testing.T) {
	t.Parallel()
	for round, p := range bothPrompts(t) {
		t.Run(round, func(t *testing.T) {
			require.NotContains(t, p, "%!", "every argument has its place")

			notYet := ruleOn(t, p, "the time to measure has not passed")
			require.Contains(t, notYet, `is no point and no reason for a "back"`)
			for _, part := range []string{`into "not_checked"`, "the task that checks it", "the version that has to run", "the time to measure", "Never say that it passed"} {
				require.Contains(t, notYet, part)
			}
			failed := ruleOn(t, p, "already shows a violation")
			require.Contains(t, failed, "is a point, also when its time is not over")
			require.NotContains(t, failed, "not_checked")
			noRun := ruleOn(t, p, "cancelled, never started or has not ended")
			for _, part := range []string{`is no point and no reason for a "back"`, "also when the task or the hand-over names that run as its proof", "No run at exactly this commit is required", `Put it into "not_checked"`, "by reading them, and run at most one test in all"} {
				require.Contains(t, noRun, part)
			}
			require.Contains(t, ruleOn(t, p, "red run of a later commit"), "is by itself no point: a red main gets a task of its own. A fault of this change that you can show is a point, whatever CI says")
			require.Contains(t, ruleOn(t, p, "failed in the commit's own run"), "it is a point when this change causes it")
			require.Contains(t, codexPrompt(&proto.Run{TaskKey: "DEMO-1", ReviewTasks: []string{"DEMO-2"}}), ciRule, "the review of an epic")
			require.Contains(t, ruleOn(t, p, "does not log"), "a defect of the code: a point")

			allowed := ruleOn(t, p, "A compromise that is allowed")
			require.Contains(t, allowed, "give no point for it")
			lost := ruleOn(t, p, "breaks the conditions of the compromise")
			require.Contains(t, lost, "is a point. So is lost data")
			require.Contains(t, lost, "unless the owner allowed exactly that")
			require.Contains(t, ruleOn(t, p, "allows or moved out of the task is not open"), "do not give it again")
			require.Contains(t, ruleOn(t, p, "a person took out of the task"), "One that an agent took out is none only when")

			require.Contains(t, p, nitsAlone)

			advice := ruleOn(t, p, "Advice that needs no fix")
			require.Contains(t, advice, `is no point and never a "should"`)
			require.Contains(t, ruleOn(t, p, "one point per invariant"), "a table of all cases you know, each with how to reproduce it")
			require.Contains(t, ruleOn(t, p, "takes 500 characters"), "20 points and 10000 characters", "review_task refuses more")
			require.Contains(t, ruleOn(t, p, "is no agreement"), "the newest answer on a topic")
			require.Contains(t, ruleOn(t, p, "says that comments are left out"), "read them all with the call it names before you judge")
		})
	}
}

// One sentence says which severities need a back. No other makes a back of a finding
// whatever its severity, or a nit that is still open would get two answers.
func TestVerdictRules_OnlyTheSeverityMakesABack(t *testing.T) {
	t.Parallel()
	prompts := bothPrompts(t)
	prompts["whole"] = codexPrompt(&proto.Run{TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "2222222222", ReviewEarlier: &model.EarlierBack{SHA: "1111111111", Points: twoPoints}})
	prompts["epic"] = codexPrompt(&proto.Run{TaskKey: "DEMO-1", ReviewTasks: []string{"DEMO-2"}})
	for round, p := range prompts {
		require.Equal(t, 1, strings.Count(p, nitsAlone), round)
		for _, wrong := range []string{`points of a "back"`, `point of a "back"`, "not a back", `it is a "back"`, "nothing has to be fixed"} {
			require.NotContains(t, p, wrong, round)
		}
	}
	require.Contains(t, prompts["whole"], "These findings are points, each at its real severity: an earlier point that is still open")
}

func TestVerdictRules_ARepeatReview(t *testing.T) {
	t.Parallel()
	p := bothPrompts(t)
	const newCase = "A new case of an invariant"
	require.NotContains(t, p["first"], newCase, "no earlier point to add it to")
	again := ruleOn(t, p["fix"], newCase)
	require.Contains(t, again, `post it with "new_case": true, also when production hits it now`)
	require.Contains(t, p["fix"], `post it again with "unfixed": true and its likelihood as it is now`)
	require.Contains(t, p["fix"], `Any other finding that needs a fix goes into "follow_ups"`)

	// The whole change is read again when the fix is not known: the same rules.
	whole := codexPrompt(&proto.Run{TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "2222222222", ReviewEarlier: &model.EarlierBack{SHA: "1111111111", Points: twoPoints}})
	require.Equal(t, again, ruleOn(t, whole, newCase))
	for name, text := range map[string]string{"fix": p["fix"], "whole": whole} {
		require.NotContains(t, text, "whatever its severity", name)
		for line := range strings.Lines(text) {
			if strings.Contains(line, "is it fixed") || strings.Contains(line, "of these points fixed") {
				require.Contains(t, line, "unless a decision in force allows it or moved it out of the task", name)
			}
		}
	}
}

// After a rebase the fix cannot be told from the rest. That alone sends nothing back
// that is known to have nothing to do with it.
func TestVerdictRules_ARangeThatCannotBeRead(t *testing.T) {
	r := &proto.Run{TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "2222222222", ReviewEarlier: &model.EarlierBack{SHA: "1111111111", Points: twoPoints}}
	p := codexPrompt(r)
	require.NotContains(t, p, "every finding that needs a fix is a point")
	_, rule, ok := strings.Cut(p, `Any other new should or nit outside that range becomes a follow-up`)
	require.True(t, ok)
	rule, _, _ = strings.Cut(rule, "\n")
	require.Contains(t, rule, "When you could not read that range, this stays so for a should or nit that you know has nothing to do with the fix")
	require.Contains(t, rule, "one that you cannot place is a point")
	require.Contains(t, ruleOn(t, p, `"Points of older reviews" in the task data`), "and a new case of its invariant a follow-up as above")
}

// What two models settled comes with its own rules, after the common ones.
func TestVerdictRules_BesideSettledDecisions(t *testing.T) {
	r := &proto.Run{TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "2222222222"}
	r.ReviewAgreed = []model.AgreedDecision{{Comments: []model.DecisionComment{{ID: "65f0c0a1", By: "bob", Model: "Codex", At: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), Text: "Agree"}}}}
	require.Regexp(t, `(?s)What was decided sets the bounds.*Two models settled decisions.*Everything below, and.*Settled decisions, the oldest first`, codexPrompt(r))
}

// A sometimes or theoretical finding without a harm never sends the task back and
// never gets lost: every round files it as a follow-up, also when it is a
// new case of an earlier point's invariant. After a back every point, also a carried
// one, says whether the change broke something, the task is not met yet, or the case is new.
func TestVerdictRules_ARareCaseIsAFollowUp(t *testing.T) {
	t.Parallel()
	prompts := bothPrompts(t)
	prompts["whole"] = codexPrompt(&proto.Run{TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "2222222222", ReviewEarlier: &model.EarlierBack{SHA: "1111111111", Points: twoPoints}})
	for round, p := range prompts {
		require.Equal(t, 1, strings.Count(p, rareCase), round)
	}
	require.Contains(t, rareCase, `into "follow_ups" of the verdict yourself`)
	require.Contains(t, blockerIs, `"likelihood": "now"`)
	require.Contains(t, blockerIs, "Only these send the task back: a point that production hits now, a point with a harm at any likelihood, and a \"Regression:\"")
	require.Contains(t, rareCase, "Name a finding once, as a point or as a follow-up. When nothing else is open, the verdict is \"ok\".")
	for _, round := range []string{"fix", "whole"} {
		require.Contains(t, ruleOn(t, prompts[round], "A new case of an invariant"), `post it with "new_case": true, also when production hits it now`, round)
		require.Contains(t, prompts[round], "from the second on only a blocker does", round)
		require.NotContains(t, prompts[round], laterRounds, "a run of an older hub has no round")
	}
	third := codexPrompt(&proto.Run{TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "2222222222", ReviewEarlier: &model.EarlierBack{SHA: "1111111111", Points: twoPoints}, ReviewRound: 3})
	require.Contains(t, third, "This is review number 3 of this task")
	require.Contains(t, third, laterRounds)
	first := codexPrompt(&proto.Run{TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "2222222222", ReviewRound: 1})
	require.Contains(t, first, "This is review number 1 of this task", "a first review gets its round too")
	require.NotContains(t, first, laterRounds)
	require.Contains(t, first, "A \"should\" is a fault of this change that a user or production meets")

	require.NotContains(t, prompts["first"], regressionOrNew, "no earlier back to tell new points from")
	for _, round := range []string{"fix", "whole"} {
		require.Equal(t, 1, strings.Count(prompts[round], regressionOrNew), round)
	}
	for _, word := range []string{`also one taken over from an earlier "back"`, `"Regression:" when the change of this task loses something that worked before it`, `"Unmet:" when the Done or a scenario of the task is not met yet`, `else "New case:"`, `A new case of an earlier finding may get "new_case": true`, `Never set that for an earlier point that is still open, a point with a harm`} {
		require.Contains(t, regressionOrNew, word)
	}
}
