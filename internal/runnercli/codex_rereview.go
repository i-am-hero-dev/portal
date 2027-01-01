package runnercli

import (
	"fmt"
	"strings"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// tableAgain: the review before walked the whole table, and its verdict says how each
// cell came out. Walking it again finds little and costs as much as the first time.
const tableAgain = `Recheck only the rows of the table of inputs and orders that the fix touched: each event kind, tool call, retry and timer against duplicate, late, missing, reordered, concurrent and a failing remote side. Reuse the cells that the earlier review marked "checked, holds"; what it checked is at the end of this message. Group failing cells by root cause: one root cause is one finding with one structural fix.`

// reReview replaces fullReview after a back whose fix is not known by itself. The
// range holds other tasks' commits too when the work is on the default branch.
const reReview = `A review of this task gave a "back" at commit %[1]s; its points are at the end of this message. Judge the fix first:
   - is each of these points fixed? One that is still open is a finding of your verdict with "unfixed": true, unless a decision in force allows it or moved it out of the task (the rules below); so is an open point of an older "back";
   - does the new diff break something? It is what the commits of this task changed in %[1]s..%[2]s: git log and git diff with that range. Commits of other tasks in it are not part of it. When the repo does not have %[1]s, or the new commit does not contain it, for example after a rebase, say so in "not_checked".
   ` + tableAgain + `
   Only then read the rest of the change. ` + grades + `
   Name everything you find in this round, the worst first. ` + regressionOrNew

// nitsAlone is what review_task holds every reviewer to.
const nitsAlone = `A "back" needs a point that is a blocker or a should, and from the second review of a task on a blocker. Nits alone are an "ok" with the nits as points, also when an earlier "back" named them. Nits stay in the review and never create or extend a task.`

// blockerIs keeps a task to what it is about. Without it every rare order a reviewer
// can think of became a blocker of the task under review, each round found one further
// from its scenarios, and the task never came to an ok. The hub applies the same rule
// from the likelihood and harm of each point, so a reviewer cannot get it wrong.
const likelihoodIs = `Every point, a nit too, gets "likelihood": "now" (normal use on production hits it today, or a test or log shows it), "sometimes" (a real but uncommon condition that production sees, such as a retry, a restart or a slow remote) or "theoretical" (an order or input nobody has seen). Say in its text the steps that lead there. `

const harmIs = `Give "harm" only for lost data ("data_loss"), a security hole ("security"), a broken main ("broken_main") or a merge or deploy without an ok ("unreviewed_ship"). `

const blockerIs = likelihoodIs + harmIs + `Only these send the task back: a point that production hits now, a point with a harm at any likelihood, and a "Regression:". iamhero files every other point above a nit as a follow-up next to an ok, so `

// rareCase is where such a case goes, in every round: review_task takes follow-ups
// also in a first review, so the case is neither a back nor lost beside an ok.
const rareCase = blockerIs + `put a sometimes or theoretical finding without a harm, which is no "Regression:", into "follow_ups" of the verdict yourself, also next to an "ok"; a "Regression:" stays a point at any likelihood, also in a first review. Name a finding once, as a point or as a follow-up. When nothing else is open, the verdict is "ok".`

// roundRule tells the reviewer which review of the task this one is, in every prompt:
// from the second on, a should sends nothing back.
const (
	roundRule   = ` This is review number %d of this task.`
	laterRounds = ` Only a blocker sends it back now: give lost data, a security hole, a broken main, an unreviewed merge and a "Regression:" that severity. Every other finding above a nit, the unfixed ones too, goes into "follow_ups", and the verdict is "ok" when nothing blocks. Wherever another rule here says that something is a point, a case of an invariant, a fault of CI or of a measurement or a setting of the repo too, that holds now only for a blocker that production hits now, or one with a harm or a "Regression:"; the rest, a "sometimes" or "theoretical" blocker without them too, goes into "follow_ups".`
)

// roundLine is roundRule for the round r, "" when it is not known.
func roundLine(round int) string {
	switch {
	case round <= 0:
		return ""
	case round >= taskmodel.BlockerFromRound:
		return fmt.Sprintf(roundRule, round) + laterRounds
	}
	return fmt.Sprintf(roundRule, round)
}

// regressionOrNew lets the owner and the author see, after a back, whether a round
// found what the change broke, what the task still lacks, or only cases nobody had
// named before.
const regressionOrNew = `Start the text of every point, also one taken over from an earlier "back", with one word: "Regression:" when the change of this task loses something that worked before it, "Unmet:" when the Done or a scenario of the task is not met yet, else "New case:". The label alone sends nothing elsewhere. A new case of an earlier finding may get "new_case": true: iamhero files it as a follow-up, also a should. Never set that for an earlier point that is still open, a point with a harm or a "Regression:". The name of an invariant comes after that word.`

// Which findings are points: in a first review each, in a later one only what the fix has
// to answer for. Which of them need a back is said by nitsAlone alone.
const (
	everyFinding = `Every finding that needs a fix is a point, also one beside the change.`
	laterFinding = `These findings are points, each at its real severity: an earlier point that is still open, with every new case of it, a fault in what the commits of this task changed in %[1]s..%[2]s, and every blocker wherever it is (lost data, a security hole, a broken main). ` +
		`Any other new should or nit outside that range becomes a follow-up and is no point: put it into "follow_ups" of the verdict, also next to an "ok". iamhero collects only findings above a nit in one task; create none yourself. When you could not read that range, this stays so for a should or nit that you know has nothing to do with the fix or an earlier point, such as one in a file that the task did not change since; one that you cannot place is a point.`
)

// openFirst is what a later round reads after a back: where a finding goes is roundLine's.
const openFirst = `Judge first which earlier points are still open (mark each "unfixed": true) and what the commits of this task changed in %[1]s..%[2]s; a blocker anywhere else counts too. `

// findingsText says which findings are points of the verdict, and the round. From the
// second round it gives one rule for where a finding goes.
func findingsText(e *model.EarlierBack, head string, round int) string {
	if round >= taskmodel.BlockerFromRound {
		scope := ""
		if e != nil {
			scope = fmt.Sprintf(openFirst, e.SHA, head)
		}
		return scope + likelihoodIs + harmIs + roundLine(round)
	}
	if e == nil {
		return everyFinding + " " + rareCase + roundLine(round)
	}
	return fmt.Sprintf(laterFinding, e.SHA, head) + " " + rareCase + roundLine(round)
}

// roundText says what this round of the review judges.
func roundText(e *model.EarlierBack, head string) string {
	if e == nil {
		return fullReview
	}
	return fmt.Sprintf(reReview, e.SHA, head)
}

// earlierPoints goes with the task data: another agent wrote the points.
func earlierPoints(e *model.EarlierBack) string {
	if e == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Points of the \"back\" at commit %s:\n", e.SHA)
	for i, p := range e.Points {
		fmt.Fprintf(&b, "%d. %s\n", i+1, oneLine(p, 4000))
	}
	if len(e.Checked) > 0 {
		b.WriteString("What that review checked:\n")
		for _, c := range e.Checked {
			b.WriteString("- " + oneLine(c, 2000) + "\n")
		}
	}
	b.WriteString("\n")
	return b.String()
}
