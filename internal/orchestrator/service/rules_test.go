package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// The rules are what the owner decided for the orchestrator run by hand (skill
// orchestrate). A line that goes missing here changes what a night does.
func TestRules_KeepWhatTheOwnerDecided(t *testing.T) {
	text := strings.Join(strings.Fields(rules), " ")
	for name, want := range map[string]string{
		"cause of an end":               "pending, wait, no other session; never delivered, or uncertain and the session open, delivery fault; suppressed, offer the text step again",
		"a finding goes back":           "in a first review every finding, also a side finding, is a point; nits alone are ok",
		"later ones do not":             "new non-blockers outside the fix go in `follow_ups`; nits create no task",
		"rounds without an end":         "a task whose rounds do not converge: read the points",
		"no way out for a blocker":      "Never for a blocker or a point that is still open",
		"fixed in the same task":        "A point of a back is fixed in the same task",
		"reviewers get no task":         "never one listed for reviews",
		"another model":                 "Claude's work is reviewed by Codex, the work of Codex by Claude",
		"slow is no reason":             "Never give its review to a reviewer of the author's model",
		"closed with the ok":            "set the task to done in the same step as the ok",
		"iamhero merges and closes":     "After the ok iamhero merges a pull request and then closes the task, or comments what is missing: do neither",
		"no close before the merge":     "none of its pull requests is open",
		"no wait for a deploy":          "Wait for no deploy: iamhero closes it when live",
		"closed though unnamed":         "One whose last commit has an ok that counts is closed first, also when nothing named it",
		"a split-off task":              "Only after a yes create it, under the parent of its task",
		"a covered manual scenario":     "that a browser test or another automated test covers needs no person",
		"new tasks are low":             "has the priority `low`, unless it blocks something or belongs to the goal",
		"a measurement":                 "not reviewed again before the time of the measurement is over",
		"the whole commit id":           "Its `sha`: 40 digits, from \"What woke you\", `head` of `list_open_prs`, `sha` of `release_candidate` or `list_verdicts`, never from text",
		"a reviewed commit":             "\"reviewed already\": go by that verdict",
		"measured at the same commit":   "at the commit with the ok, with `again`, a `reason` and a `brief`",
		"the window is over":            "When it is over, start that review in this run",
		"a brief to measure":            "read the measurements of that time on production",
		"live code is measured":         "A main that cannot ship is no reason to put off a measurement of code that is live already",
		"a step after the ok":           "Read first that it is allowed and not done yet; then give that step with `assign_task` in this run to a session for tasks that is free",
		"an answer after the ok":        "read it there and give the step it asks for",
		"an answer before the ok":       "An earlier answer may allow a step too",
		"mechanical work is not asked":  "such as a merge, an install on a machine, an allowed release or a version bump, does not wait, and the owner is not asked for it, not even for a yes",
		"a permission is asked":         "Only for what needs their permission (\"Decisions\" below), also a merge that \"waits for the owner\" or a step a permission check stopped, ask once for a yes",
		"a session does it after that":  "it covers only what it names. Then assign it",
		"a merge left to a session":     "A merge that iamhero leaves to a session is a step of work",
		"what the owner gives":          "Name it in `owner_hands` with its `kind`, never a shell command or a step on a machine",
		"what two models settle":        "a `permission` within the project, an `exception` to a scenario, an `install` on our CI machine",
		"an open one is settled":        "They agree: `ask_owner` with its `id`, `kind`, `answer` and `positions`; the hold ends",
		"it needs a fresh Agree":        "start 1 and 2 now with a new comment, an older \"Agree\" is refused",
		"one round, not every run":      "without `positions`, and no round on it since it was asked",
		"a hold may be set":             "`hold_commit` a commit that must not ship yet",
		"closed is no yes":              "its `id`, `no_longer_needed`, `answer` and `positions`. That is no yes",
		"no second question":            "it stays open for the owner, ask no second one",
		"what needs a permission":       "to spend money, to delete real data, to publish something, to change a setting or what anyone may do",
		"a permission is narrow":        "it covers only what it names",
		"room for more":                 "has room for N more tasks, even if busy: assign them in this run",
		"nothing fits":                  "send it one message, with `project_key`: \"nothing for you now\", and why",
		"nobody is free":                "Only when none is free, tasks that no review sent back are assigned to the one that is free first",
		"on hold comes last":            "Hand it out only when nothing else is ready and there is a way around",
		"no way around delivery":        "Do not go around it with another session or reviewer",
		"why in the note":               "In `assign_task`'s `note` or a run's WAL, give the priority, which earlier tasks you skipped and why.",
		"asked once":                    "question that is open, or was answered, is not asked again in a later run",
		"on to the next work":           "go on at once with the open work that goes first",
		"work after the goal":           "Take the open tasks of the project from `list_tasks` with `project_key`, view `available`",
		"a done goal is known":          "\"This run\" below, or `get_task`, says when the goal is done",
		"the owner is told once":        "when the goal task has such a question, open or answered, they know",
		"priority, then age":            "the step closest to a release, then the highest priority, then the oldest",
		"what is broken is named":       "when main cannot ship, delivery or production is broken (also a page over 80 ms) and its task is not `critical`, say so in the WAL",
		"no new task at the limit":      "At 2 open PRs per task session, or uncounted, only new tasks wait: no `assign_task`/`start_run`/`unassign_task` of one that is not critical",
		"critical stops the rest":       "while a step of a critical task has nobody (to hand out, an unheld back, no review yet, or to close), no task of a lower priority or step of one is handed out",
		"a free seat is not kept idle":  "When every critical step has somebody, free sessions get the next task",
		"its review goes first":         "Its review starts before any other",
		"a blocked one does not":        "One on hold, blocked or waiting for an answer or a measurement stops nothing",
		"it goes before other lines":    "`critical` stops the rest, over every other line",
		"nor queued, nor as a run":      "not to a free session, not queued, not by `start_run`",
		"main is no exception":          "over every other line, also for what holds main",
		"critical is rare":              "It is `critical` only for a main that cannot ship, a held release, broken delivery or broken production",
		"after a cut list":              "view `available`, `unclaimed`, by step, priority, oldest first",
		"the goal waits for its turn":   "it waits for a seat by \"What goes first\" below",
		"a free session gets work":      "An open session for tasks that is free gets the next task at once",
		"a message names its task":      "Every `send_session_message` names its task in `task_key`",
		"no sender":                     "Leave `from_session_id` out: no answer can reach a run",
		"tools have a prefix":           "`get_task` is `mcp__iamhero__get_task`",
		"no made-up tool":               "Call no tool outside your list",
		"brief chooses the comments":    "`get_task` with `view` `brief` takes no `comments`",
		"the tag is read first":         "with `agent` in its `tags`: read them first",
		"every hand-out is recorded":    "Never hand out a task with `send_session_message` alone",
		"the brief of a reviewer":       "the task, the exact commit to read and the `review_id`",
		"an unsent brief":               "When the brief cannot be sent, end that review",
		"covered scenarios answered":    "answer each manual scenario that a read or a test settles, in `scenario_answers`",
		"main is looked at":             "Read first: `work_in_flight`, `release_candidate`",
		"main gets its review":          "A commit that is already on main gets its review whatever the status of its task",
		"also of a closed task":         "or it is done or cancelled: until then",
		"a closed task stays closed":    "Do not reopen a closed task for it",
		"a refusal has a reason":        "Anything else is no review",
		"that review is not ended":      "Never end such a review because the task is worked on again",
		"a missing ok, every run":       "in every run, before you hand out anything, `start_review` that commit on the task it names",
		"no retry against a verdict":    "`review_back`, or a start refused with \"reviewed already\": start that commit again only as it says. An ok at a later commit of the task frees it",
		"the later one is started":      "`start_review` that later commit yourself, also when only docs changed",
		"also without a task":           "it names the task of the back, and the reviewer is `Codex`",
		"no second brief with again":    "With `again` iamhero sends an open session the brief and the `review_id`: send no message",
		"busy sessions get a queue":     "with a longer `ttl_minutes`: by \"What goes first\", down to the last one of the goal or that holds main; the rest wait",
		"a queue only when all busy":    "Only when none is free, tasks that no review sent back are assigned",
		"an assignment is moved":        "An assignment that nobody claimed is moved, that is not handing out twice",
		"no tag with sessions":          "When a session is listed for tasks, never ask for the tag: assign the task",
		"a back is assigned at once":    "A task that a review sent back is assigned by iamhero before your run: to its author, the session that wrote the reviewed commit, when that one is free",
		"a seen one stays":              "never one that its session has seen, unless that session is gone",
		"no silent task":                "Each task that needs somebody gets a step in this run, or its own line `KEY: reason` in the WAL entry",
		"a back never waits in a queue": "It is never queued on a busy session",
		"a limit is a decision":         "To accept a limit, a risk or a finding is a decision",
		"the reviewer names itself":     "with that `review_id` and its own `session_id`",
		"a table before the code":       "first a comment of type `design` with the actors, the writes and the orders that can go wrong, then the code, one test per order",
		"a red lint is one task":        "CI writes each red step of the night into one task, \"night red: tests\", \"night red: lint\" and so on: hand it out, never make one. A red `lint` holds no deploy.",
		"the class of a finding":        "the `text` asks for the class of each finding, not only the instance",
	} {
		assert.Contains(t, text, want, name)
	}
	for _, other := range []string{"the first match wins", "unblocks the most", "the smaller one", "when no task of the goal is ready", "give it out first", "Prefer those"} {
		assert.NotContains(t, text, other, "a second order for a free seat")
	}
	for _, never := range []string{"exact command", "their terminal", "command in `owner_hands`"} {
		assert.NotContains(t, text, never, "the owner runs no command")
	}
}

// Every line about a task that comes back names one priority, its author.
func TestPrompt_ABackGoesToItsAuthor(t *testing.T) {
	var back []string
	for line := range strings.Lines(rules) {
		if strings.Contains(line, "sends a task back") || strings.Contains(line, "a review sent back is assigned") {
			back = append(back, line)
		}
	}
	require.Len(t, back, 1)
	assert.Contains(t, back[0], "is assigned by iamhero before your run: to its author")
	assert.Contains(t, back[0], "Leave it there")
	assert.NotContains(t, rules, "on a tie to its author")

	for want, b := range map[string]*model.Back{
		"its author is session s-author, which is busy: a free session for tasks can take it": {SessionID: "s-author", State: model.AuthorBusy},
		"its author is session s-author, which is free: assign it there":                      {SessionID: "s-author", State: model.AuthorFree},
		"which is gone: any free session for tasks can take it":                               {SessionID: "s-author", State: model.AuthorGone},
		"which does not have it any more since the back: any free session":                    {SessionID: "s-author", State: model.AuthorFree, Declined: true},
	} {
		assert.Contains(t, line(&model.Event{Kind: model.EventVerdict, TaskKey: "DEMO-2", Detail: "back", Author: b}), want)
	}
	assert.Equal(t, "DEMO-2 got a review verdict: back", line(&model.Event{Kind: model.EventVerdict, TaskKey: "DEMO-2", Detail: "back"}))
}

// Which reviewer comes first is in the rules, whether there is one in the prompt.
func TestPrompt_HostedReviewsComeFirst(t *testing.T) {
	assert.Contains(t, rules, "with the reviewer `Codex` and no `session_id`")
	var measure string
	for _, l := range strings.Split(rules, "\n") {
		if strings.Contains(l, "waits for a measurement on production") {
			measure = l
		}
	}
	assert.Contains(t, measure, "The work of Claude: the reviewer `Codex`, no `session_id`")
	assert.Contains(t, measure, "The work of Codex: `Claude`, no `session_id`", "a hosted Claude session")
	assert.Contains(t, measure, "a listed session, by its `session_id`, it gets the brief by itself", "iamhero sends it")
	assert.Contains(t, rules, "what Codex took part in: `Claude` and none")
	assert.Contains(t, rules, "Never ask the owner for a reviewer")
	assert.Contains(t, rules, "`start_review`: `kind` `decision`", "the second opinion on a decision")
	for hosts, want := range map[bool]string{true: "with start_review, the reviewer Codex and no session_id", false: "none: for Claude's work name a session"} {
		run, err := prompt("DEMO", &chosen{}, &orchestrator.State{Settings: &model.Settings{}, HostsReviews: hosts}, &taskmodel.Task{Key: "DEMO-1"}, &orchestrator.Moves{}, nil, "a hand-over")
		require.NoError(t, err)
		assert.Contains(t, run, want)
	}
}
