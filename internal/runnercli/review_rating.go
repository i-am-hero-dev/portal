package runnercli

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	taskmodel "iamhero.dev/internal/task/model"
)

// ratingRule asks the reviewer of a runner for what review_task asks of a session. It
// only rates: the hub counts the backs again when the verdict comes, and decides.
// shouldIs narrows what a should is and ends the rounds; every reviewer of a runner gets it.
const shouldIs = `A "should" is a fault of this change that a user or production meets on a path the change makes or touches: a wrong result, lost or duplicated data, a security hole, a broken main or a regression. No should, but a follow-up or a line in "checked": a crash or race that needs two failures at once, a missing test of a case that works, hardening against inputs nobody sends, a design that would be nicer, a gap outside the Done. Only the first review of a task sends it back for a should; from the second on only a blocker does (lost data, a security hole, a broken main, an unreviewed merge and a "Regression:" are blockers at any likelihood: give each as a finding of that severity, never as a follow-up), and every should is a follow-up, the unfixed ones too. In a review of a task that iamhero itself made to collect review findings (get_task: collects_findings true; a title or a system creator alone does not make one), where a finding goes is as in any task: in the first review a should that is likely now, and one with a harm or a "Regression:", still sends it back (with review_task a point of the back). Only what is kept for later differs there (with review_task "follow_ups"): it stays in this review and makes no new task, so put the steps that reproduce each into its text, within 500 characters. `

const ratingRule = `Rate every finding, a nit too, by "likelihood": "now" (normal use hits it today, or a test or log shows it), "sometimes" (a real but uncommon condition such as a retry, a restart or a slow remote) or "theoretical" (an order or input nobody has seen). Say in the text the steps that lead there. Only when it is one of these, add "harm": "data_loss", "security" (a security hole), "broken_main" (the default branch no longer builds or passes) or "unreviewed_ship" (something is merged or deployed without an ok). Begin the text with "Regression:" when the change loses something that worked. Only what is likely now, has a harm or is a regression sends the work back; the rest is kept for later. ` + shouldIs + `Say in the text of a should how it is reached and what the user sees. iamhero counts the reviews and decides, you only rate, so rate honestly and do not raise one to get it fixed. When you can search the tasks (search_tasks) and another task of the project already covers a finding that is kept for later, put its key in "covered_by". When unsure, name the task in the text and leave "covered_by" out.`

// ratingText is ratingRule with the review round of the task as it was when the run was
// leased. 0 is a round that is not known, as from an older hub: then it names none.
func ratingText(round int) string {
	if round <= 0 {
		return ratingRule
	}
	text := fmt.Sprintf("%s This is review round %d of the task.", ratingRule, round)
	if round >= taskmodel.BlockerFromRound {
		text += ` So only a blocker sends it back now: give lost data, a security hole, a broken main, an unreviewed merge and a "Regression:" the severity "blocking". Rate everything else as it is, it is kept for later.`
	}
	return text
}

// findingsShape is the file that the reviewer writes.
const findingsShape = `{"summary":"one or two sentences","findings":[{"severity":"blocking|should-fix|nit","likelihood":"now|sometimes|theoretical","harm":"left out, or data_loss|security|broken_main|unreviewed_ship","file":"path/in/repo.go","line":12,"text":"what is wrong and what to do","covered_by":"left out, or the key of a task that covers it"}],"checked":["left out, or what you looked at and what you name without it being a finding"]}`

// harms are the ones the hub knows, by how a reviewer may write them without underscores.
var harms = map[string]string{
	"dataloss": taskmodel.HarmDataLoss, "lostdata": taskmodel.HarmDataLoss,
	"security": taskmodel.HarmSecurity, "securityhole": taskmodel.HarmSecurity,
	"brokenmain": taskmodel.HarmBrokenMain, "unreviewedship": taskmodel.HarmUnreviewedShip,
}

// cleanRating puts the likelihood and the harm in words the hub knows. A bad one never
// costs the whole review, and none changes the other: without a likelihood that the hub
// knows the finding is taken as likely now, and a harm that nobody knows is dropped.
func (f *ReviewFinding) cleanRating() {
	word := func(s string) string {
		return strings.NewReplacer("-", "_", " ", "_").Replace(strings.ToLower(strings.TrimSpace(s)))
	}
	f.Likelihood, f.Harm = word(f.Likelihood), word(f.Harm)
	if !slices.Contains([]string{taskmodel.LikelyNow, taskmodel.LikelySometimes, taskmodel.LikelyTheoretical}, f.Likelihood) {
		f.Likelihood = taskmodel.LikelyNow
	}
	f.Harm = harms[strings.ReplaceAll(f.Harm, "_", "")]
	if f.Severity == sevNit && f.hard() {
		f.Severity = sevShouldFix // lost data or a regression is no nit, whatever it is called
	}
}

// hard: the hub sends the task back for it at any likelihood and in any round.
func (f *ReviewFinding) hard() bool {
	return f.Harm != "" || strings.HasPrefix(f.Text, taskmodel.RegressionLabel)
}

// worstFirst orders the findings so that the ones cut off at the end are those that
// matter least: hard ones first, then what is likely now, then by severity.
func worstFirst(a, b ReviewFinding) int {
	first := func(x, y bool) int {
		switch {
		case x == y:
			return 0
		case x:
			return -1
		}
		return 1
	}
	return cmp.Or(first(a.hard(), b.hard()), first(a.Likelihood == taskmodel.LikelyNow, b.Likelihood == taskmodel.LikelyNow),
		cmp.Compare(a.Severity, b.Severity)) // blocking, should-fix
}
