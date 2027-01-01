package main

import (
	"slices"
	"strings"
	"time"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/pkg/temporaltest"
)

// startWaitsCases: two pull requests waited for the one that is merged, and the first of
// them waits for the start of its checks. An older workflow goes on to the second at once.
func startWaitsCases() []temporaltest.Case {
	const check, second = "automerge.check_and_merge", `{"repo":"acme/app","pr":9,"sha":"0c9d2f1e4b7a"}`
	merged := `{"action":"merge","again":[` + pull + `,` + second + `]}`
	waits := `{"action":"wait","reason":"the pull request changed just before its checks were started"}`
	return []temporaltest.Case{
		{Workflow: "automerge.pr", Name: "others-wait-for-their-checks", Input: pull, Steps: steps{pass(22 * time.Second)}, Answers: answers{check: gives(merged, waits, `{"action":"block"}`, `{"action":"block"}`)}},
		{Workflow: "automerge.pr", Name: "before-others-wait-for-their-checks", Input: pull, Before: []string{"waits-for-the-start-of-checks"}, Answers: answers{check: gives(merged, waits, `{"action":"block"}`)}},
	}
}

// soonCases: GitHub refuses a merge or still computes. That is looked at again within
// seconds; an older workflow waits like for any check, and not at all for a second pull request.
func soonCases() []temporaltest.Case {
	const check = "automerge.check_and_merge"
	refused := `{"action":"wait","reason":"GitHub refused the merge just now, it is judged again"}`
	computing := `{"action":"wait","reason":"GitHub is still computing whether the PR is mergeable"}`
	before, others := []string{"waits-that-are-over-soon"}, `{"action":"merge","again":[`+pull+`]}`
	return []temporaltest.Case{
		{Workflow: "automerge.pr", Name: "refused-twice-then-merged", Input: pull, Steps: steps{pass(3 * time.Second), pass(6 * time.Second)}, Answers: answers{check: gives(refused, refused, `{"action":"merge"}`)}},
		{Workflow: "automerge.pr", Name: "before-still-computing", Input: pull, Before: before, Steps: steps{pass(22 * time.Second)}, Answers: answers{check: gives(computing, `{"action":"merge"}`)}},
		{Workflow: "automerge.pr", Name: "another-is-refused", Input: pull, Steps: steps{pass(3 * time.Second), pass(6 * time.Second)}, Answers: answers{check: gives(others, refused, refused, `{"action":"merge"}`)}},
		{Workflow: "automerge.pr", Name: "swept-look-ends", Input: strings.Replace(pull, `}`, `,"swept":true,"short":true}`, 1), Steps: steps{pass(3 * time.Second)}, Answers: answers{check: gives(computing, `{"action":"wait","reason":"tier gates wait: another PR of the task"}`)}},
		{Workflow: "automerge.pr", Name: "before-another-still-computing", Input: pull, Before: before, Answers: answers{check: gives(others, computing)}},
	}
}

// lookAgainCases are how an auto-merge goes on where it once ended, each with the
// run of an older workflow that ends there.
func lookAgainCases() []temporaltest.Case {
	const check, report = "automerge.check_and_merge", "automerge.report_unreadable"
	asked, older := signal("look", ""), []string{"look-again-at-the-end"}
	unreadable := temporaltest.Answer{Fails: "502", Type: automerge.ErrTypeUnreadable}
	waits := temporaltest.Answer{Fails: "no room", Type: "ReportWaits"}
	// The ok comes while the pull request that waited for this one is judged.
	blocked := []temporaltest.Answer{{JSON: `{"action":"block","again":[` + pull + `]}`}, {Fails: "no access", Signal: &asked}}
	return []temporaltest.Case{
		{Workflow: "automerge.pr", Name: "asked-again-while-another-fails", Input: pull, Answers: answers{check: slices.Concat(blocked, gives(`{"action":"merge"}`))}},
		{Workflow: "automerge.pr", Name: "before-asked-again-while-another-fails", Input: pull, Before: older, Answers: answers{check: blocked}},
		{
			Workflow: "automerge.pr", Name: "report-waits", Input: pull, Steps: steps{pass(22 * time.Second), pass(22 * time.Second)},
			Answers: answers{check: {unreadable}, report: {waits, waits, {}}},
		},
		{Workflow: "automerge.pr", Name: "before-report-waits", Input: pull, Before: older, Answers: answers{check: {unreadable}, report: {waits}}},
	}
}
