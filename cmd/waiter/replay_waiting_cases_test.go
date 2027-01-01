package main

import (
	"fmt"
	"strings"
	"time"

	"iamhero.dev/pkg/temporaltest"
)

// waitingCases stay for minutes or days: a deploy finds these running.
func waitingCases() []temporaltest.Case {
	run := `{"tenantID":"acme","runID":"` + exampleID + `"}`
	plan := answers{
		"agent.gather-planning-context": gives(`{"context":{"task":{"title":"Paint the fence"}},"gatherDurationMs":5}`),
		"agent.analyze-with-llm":        gives(`{"parsedPlan":{"subtaskCount":2},"tokensUsed":10}`),
		"agent.generate-subtasks":       gives(`{"subtaskCount":2,"planID":"` + exampleID + `"}`),
	}
	planning := `{"tenantID":"acme","projectID":"` + exampleID + `","taskID":"` + exampleID + `","planningRunID":"` + exampleID + `"}`
	verdict := signal("verdict", "")
	pushed := signal("pushed", `{"repo":"acme/shop","shas":["`+strings.Repeat("a1", 20)+`"],"at":"2026-01-02T12:00:00Z"}`)
	project := `{"tenantID":"acme","projectID":"` + exampleID + `"}`
	merged := `{"tenantID":"acme","taskID":"` + exampleID + `"}`
	return []temporaltest.Case{
		{Workflow: "runner.run", Name: "waits-for-the-timer", Input: run, Steps: steps{signal("run-changed", `"running"`), pass(32 * time.Second)}},
		{
			Workflow: "runner.run", Name: "tells-that-it-waits", Input: run,
			Answers: answers{"runner.check-run": gives(`{"over":false}`, `{"over":false}`, `{"over":false}`, `{"over":true}`)},
			Steps:   steps{signal("run-changed", `"waiting"`), signal("run-changed", `"running"`), signal("run-changed", `"done"`)},
		},
		{
			Workflow: "runner.run", Name: "before-waiting-push", Input: run, Before: []string{"waiting-push"},
			Steps: steps{signal("run-changed", `"waiting"`), signal("run-changed", `"running"`)},
		},

		{Workflow: "task.hold.end", Name: "announced", Input: `{"tenant_id":"acme","task_id":"` + exampleID + `"}`},
		{Workflow: "agent.planning", Name: "waits-for-approval", Input: planning, Answers: plan},
		{Workflow: "agent.planning", Name: "approved", Input: planning, Answers: plan, Steps: steps{signal("plan_approval", `{"approved":true,"approvedBy":"alice"}`)}},
		{Workflow: "agent.planning", Name: "no-context", Input: planning, Answers: answers{"agent.gather-planning-context": fails("no context")}},

		{
			Workflow: "reaction.review", Name: "verdict-after-a-timer", Input: record,
			Answers: answers{
				"reaction.begin": gives(`{"outcome":"unknown"}`, `{"outcome":"working"}`),
				"reaction.look":  gives(`{"outcome":"working"}`, `{"outcome":"over"}`),
			},
			Steps: steps{pass(62 * time.Second), pass(62 * time.Second), verdict},
		},
		{
			Workflow: "reaction.review", Name: "second-reviewer-works", Input: record,
			Answers: answers{
				"reaction.begin": gives(`{"outcome":"working"}`, `{"outcome":"working"}`),
				"reaction.look":  gives(`{"outcome":"dead","why":"the run ended"}`, `{"outcome":"working"}`),
			},
			Steps: steps{verdict, verdict},
		},
		{Workflow: "reaction.review", Name: "nobody-can-review", Input: record, Answers: answers{"reaction.begin": gives(`{"outcome":"nobody"}`)}},
		{
			Workflow: "reaction.codex_review", Name: "verdict", Input: record,
			Answers: answers{"reaction.codex_look": gives(`{"outcome":"working"}`, `{"outcome":"working"}`, `{"outcome":"over"}`)},
			Steps:   steps{verdict, verdict},
		},
		{Workflow: "reaction.codex_review", Name: "asked-anew", Input: record, Answers: answers{"reaction.codex_look": gives(`{"outcome":"renewed","renewals":1}`, `{"outcome":"over"}`)}, Steps: steps{verdict}},
		{Workflow: "reaction.codex_review", Name: "waits", Input: record, Answers: answers{"reaction.codex_look": gives(`{"outcome":"working"}`)}},
		{
			Workflow: "reaction.pushed", Name: "pushed-again", Input: `{"tenantID":"acme","taskID":"` + exampleID + `"}`,
			Before: []string{"wait-per-line"}, Steps: steps{pushed, pushed},
		},
		{
			Workflow: "reaction.pushed", Name: "each-line-by-itself", Input: `{"tenantID":"acme","taskID":"` + exampleID + `"}`,
			Answers: answers{"reaction.pushed_look": gives(`{"outcome":"later","in":2000000000}`, `{"outcome":"over"}`)},
			Steps:   steps{pushed, signal("pushed", `{"repo":"acme/shop","pr":7,"at":"2026-01-02T12:00:00Z"}`), pass(5 * time.Second)},
		},
		{
			Workflow: "reaction.pushed", Name: "waits-by-line", Input: `{"tenantID":"acme","taskID":"` + exampleID + `"}`,
			Answers: answers{"reaction.pushed_look": gives(`{"outcome":"later","in":3600000000000}`)},
			Steps:   steps{pushed},
		},

		{
			Workflow: "testtrain.follow", Name: "waits-then-over", Input: record,
			Answers: answers{"testtrain.look": gives(`"working"`, `"settling"`, `"over"`)},
			Steps:   steps{signal("look", ""), pass(62 * time.Second)},
		},
		{
			Workflow: "orchestrator.wake", Name: "waits-for-an-event", Input: project,
			Answers: answers{"orchestrator.look": gives(`{"wait":3600000000000}`, `{"wait":5000000000}`, `{"wait":3600000000000}`)},
			Steps:   steps{pass(11 * time.Second), signal("look", ""), pass(28 * time.Second)},
		},
		{
			Workflow: "orchestrator.wake", Name: "paused", Input: project,
			Answers: answers{"orchestrator.look": gives(`{"wait":3600000000000}`, `{"over":true}`)},
			Steps:   steps{pass(11 * time.Second), signal("look", ""), pass(11 * time.Second)},
		},

		{
			Workflow: "automerge.pr", Name: "merged-after-waits", Input: pull,
			Answers: answers{"automerge.check_and_merge": gives(
				`{"action":"wait","reason":"checks are running"}`, `{"action":"wait","reason":"checks are running"}`, `{"action":"merge"}`)},
			Steps: steps{pass(22 * time.Second), signal("look", "")},
		},
		{
			Workflow: "automerge.pr", Name: "waits-for-the-tier", Input: pull,
			Answers: answers{"automerge.check_and_merge": gives(`{"action":"wait","reason":"tier gates wait: another PR of the task"}`)},
		},
		{
			Workflow: "automerge.pr", Name: "judges-the-others-again", Input: pull,
			Answers: answers{"automerge.check_and_merge": gives(`{"action":"merge","again":[`+pull+`,`+pull+`]}`,
				`{"action":"wait","reason":"waiting for the tier file"}`, `{"action":"merge"}`, `{"action":"merge"}`)},
			Steps: steps{pass(22 * time.Second)},
		},
		{Workflow: "mergeclose.task", Name: "closed", Input: merged, Answers: answers{"mergeclose.look_and_close": gives(`""`)}},
		{Workflow: "mergeclose.task", Name: "waits-for-the-next-look", Input: merged, Answers: answers{"mergeclose.look_and_close": gives(`"its tier is not known"`)}},
		{
			Workflow: "mergeclose.task", Name: "another-merge", Input: merged,
			Answers: answers{"mergeclose.look_and_close": gives(`"its tier is not known"`, `""`)}, Steps: steps{signal("look", "")},
		},
		{Workflow: "mergeclose.daily", Name: "nothing-open", Answers: answers{"mergeclose.find_open": gives(`[]`), "mergeclose.note_closed": gives("")}},
		{
			Workflow: "mergeclose.daily", Name: "one-closed",
			Answers: answers{
				"mergeclose.find_open":      gives(`[{"tenantID":"acme","taskID":"` + exampleID + `","key":"DEMO-1","pulls":"#1 of acme/app"}]`),
				"mergeclose.look_and_close": gives(`""`), "mergeclose.note_closed": gives(""),
			},
			Steps: steps{pass(3 * time.Minute)},
		},
		{Workflow: "automerge.project", Name: "judged", Input: project, Answers: answers{"automerge.judge_open": gives("")}},

		{Workflow: "attachments.verify_direct_upload", Name: "waits-for-the-upload", Input: until(time.Hour)},
		{Workflow: "attachments.verify_direct_upload", Name: "uploaded-waits-for-the-deadline", Input: until(time.Hour), Steps: steps{signal("uploaded", "true")}},
		{
			Workflow: "attachments.verify_direct_upload", Name: "uploaded", Input: until(5 * time.Second),
			Answers: answers{"attachments.verify_staged": gives("")}, Steps: steps{signal("uploaded", "true"), pass(6 * time.Second)},
		},
		{Workflow: "attachments.verify_direct_upload", Name: "never-uploaded", Input: until(3 * time.Second), Steps: steps{pass(4 * time.Second)}},
		{Workflow: "attachments.expire_upload", Name: "done", Input: until(time.Hour)},
		{Workflow: "pages.verify_direct_upload", Name: "uploaded-waits-for-the-deadline", Input: until(time.Hour), Steps: steps{signal("uploaded", "true")}},
		{
			Workflow: "pages.verify_direct_upload", Name: "refused", Input: until(5 * time.Second),
			Answers: answers{"pages.verify_staged": fails("not an HTML file")}, Steps: steps{signal("uploaded", "true"), pass(6 * time.Second)},
		},
	}
}

func until(d time.Duration) string {
	return fmt.Sprintf(uploadFor, time.Now().Add(d).UTC().Format(time.RFC3339))
}
