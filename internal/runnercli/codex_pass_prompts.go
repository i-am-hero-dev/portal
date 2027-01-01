package runnercli

import (
	"fmt"
	"strings"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// listFirst ends the first message of a review whose passes the runner drives.
const listFirst = `Do not post a verdict yet. End your turn with the list of your findings as JSON, and nothing after it; an empty list when you found nothing:
   {"findings":[{"severity":"blocker","root_cause":"one sentence","where":"file:line","cells":["input x order: what goes wrong"],"fix":"the one structural fix"}]}
   "severity" is blocker, should or nit, or rare for a case that is a follow-up by the rules of step 5. In the same session you are then asked what is still missing from that list, and at the end for the one verdict. iamhero refuses a verdict before that.
5. When you are asked for the verdict, and not before, these rules hold for it. `

// lookAgainAlone is for a reviewer that gets one message: nobody asks it again.
const lookAgainAlone = `When you have your list, look again for what is broken and NOT in it: at the cells you marked "checked, holds" and at the rows you did not walk, until a look finds nothing new, at most 4 looks in all. Only then post. ` + eachItsTest + ` ` + checkedTable + ` `

// eachItsTest has every finding that needs a fix bring the test that shows it.
const eachItsTest = `Each point and follow-up that is a blocker or a should needs its test. Give a "scenario": "@test", then "Scenario: <name>", then Given the order of events, When, Then the expected behaviour, each on its own line. iamhero adds it to the task that fixes it, and the author writes a test for each. When a scenario of the task shows the finding already, give its id as "scenario_id" in place of it; when no test can show it, say why in "no_test". A nit and a point with "unfixed": true need none of them.`

// checkedTable carries the table over to the next review, which rechecks only the rows
// that a fix touched. Every way to ask for a verdict has it.
const checkedTable = `"checked" has at most 20 entries of at most 500 characters. When you built the table of inputs and orders, it goes there: one entry per row, with its cells and how each came out, failing or "checked, holds". After an earlier "back" the rows that you did not recheck go there too, as that review has them: the next one sees only yours. Join rows when they are too many.`

// verdictTurn is what stands before the rules of the verdict, and what the message ends
// with. The runner asks only a Codex session again; Claude has this one message.
func verdictTurn(r *proto.Run) (before, after string) {
	if asksAgain(r) {
		return listFirst, ""
	}
	if r.ReviewMeasure { // it looks for nothing else
		return eachItsTest + " ", postFirst
	}
	return lookAgainAlone, postFirst
}

const postFirst = " Do not end your turn before your verdict is posted."

// asksAgain: the runner drives the passes of this review, so its verdict needs a code.
func asksAgain(r *proto.Run) bool { return r.ReviewCommit != "" && r.ReviewModel == "" }

// grades is the scale of the findings: by impact, or a review holds a release for
// what only costs time. What a blocker is, is said with the verdict: blockerIs.
const grades = `Grade by impact, not by how sure you are. What a blocker is, and which rare case is none, is said below with the verdict. What a should is, and in which review it sends the task back, is said below with the verdict. A nit is wording, naming, style.`

// fullReview is how a first review looks: what it leaves out costs another round. The
// table is there because a reader follows one order of events, finds a hole and stops.
const fullReview = `This is the full review: name everything you find now, the worst first, and keep nothing for a later round.
   a. List what the change touches that has state: records, statuses, holds, queues, workflows, caches of remote data.
   b. If it reacts to events or runs concurrently, build a table before you judge. Rows are the inputs: each event kind, tool call, retry and timer. Columns are the orders: duplicate, late, missing, reordered with each other row, concurrent with a verdict or a setting change, the remote side failing or unreachable, a short or ambiguous id. Check every cell against the code and the tests, and mark each one failing or "checked, holds".
   c. Group the failing cells by root cause, which is the invariant they break. One root cause is one finding: list every cell it breaks and give one structural fix. Do not give a fix per cell.
   d. ` + grades

// verdictRule says again, with the last message, which findings send the task back:
// the first one may be far behind by then. earlier is the commit of the back before.
func verdictRule(earlier, head string, round int) string {
	if earlier == "" {
		return nitsAlone + " " + findingsText(nil, head, round)
	}
	return nitsAlone + " " + findingsText(&model.EarlierBack{SHA: earlier}, head, round) + " " + regressionOrNew
}

const morePrompt = `Here are the findings so far:
%s

Find what is broken and NOT in this list. %s %sPost no verdict yet. Reply with what is new only, as the same JSON, or with the word none:
- a new root cause is a new finding, without an id;
- a new cell of a root cause in the list, or a worse impact than its severity says, is no new finding: give the "id" it has there, its "root_cause", the new "cells", the "severity" it has now, and the "fix" when that has to change.`

// Where the next pass looks: after a back only at what the fix touched.
const (
	lookAgain    = `Look at the cells you marked "checked, holds" and at the rows you did not walk.`
	lookAgainFix = `Stay with the earlier points and with what the fix touched: look at the cells of its rows that you marked "checked, holds" and at those of its rows that you did not walk.`
)

// remindPrompt goes out once when the last turn brought no verdict.
const remindPrompt = `No verdict of yours for %s was seen. If review_task took it, end your turn. Else post it now, as asked in the message before, with "verdict_code": "%s".`

// passPrompt asks for one more look. last is the pass that just ended.
func passPrompt(l *reviewPasses, last pass) string {
	unread := ""
	if last.Unread {
		unread = "Your last answer did not end with the JSON list, so none of its findings are in the list above: name them again. "
	}
	if last.Lost {
		unread += "An entry of your last answer named an id that is not in the list, and no root cause, so it was left out: name it again with its root_cause. "
	}
	where := lookAgain
	if l.Earlier != "" {
		where = lookAgainFix
	}
	return fmt.Sprintf(morePrompt, findingsJSON(l.Findings), where, unread)
}

const lastPrompt = `The search is over. Post the one verdict for %[1]s now, with the iamhero tool review_task and "verdict_code": "%[6]s". It holds every finding of all passes, one point per root cause; what is marked "rare" there goes into "follow_ups" as a should or a nit:
%[2]s

- %[3]s What the settled decisions of the task change, and the other rules of the first message, stay as they were said there.
- ` + waitsRule + `
- ` + eachItsTest + ` Without it the verdict is refused.
- %[7]s"checked" has: the commit %[4]s and your model; this line as it is: "%[5]s"; what else you looked at; and, for each production scenario that a test covers, that test.
- ` + answerManual + `
- The tool takes at most 20 points, 20 follow_ups, 500 characters in each of their fields and 10000 in the whole verdict. When yours is more, join the smallest ones and never leave a blocker out.
- Say in "not_checked" what you could not check. Pass "sha" as the first message says, and leave review_id and session_id out: iamhero knows both.
You only read: change no files, and claim or move no task. When the tool refuses the verdict, correct what it names and post it again. Do not end your turn before your verdict is posted.`

func verdictPrompt(l *reviewPasses) string {
	list := findingsJSON(l.Findings)
	if l.Passes[len(l.Passes)-1].Unread {
		list += "\nAnd what you found in your last turn, which did not end with the JSON list."
	}
	if l.Passes[len(l.Passes)-1].Lost {
		list += "\nAnd the finding of your last turn that had an id which is not in the list."
	}
	table := checkedTable + " Beside it "
	if l.Measure {
		table = "" // it built none
	}
	return fmt.Sprintf(lastPrompt, l.TaskKey, list, verdictRule(l.Earlier, l.SHA, l.Round), l.SHA, passesLine(l.Passes), l.Code, table)
}

// passesLine is what each pass brought and cost, for the comment of the verdict.
func passesLine(all []pass) string {
	parts := make([]string, 0, len(all))
	for i, p := range all {
		what, price := fmt.Sprintf("%d new", p.New), "price unknown"
		if p.Changed > 0 {
			what += fmt.Sprintf(", %d changed", p.Changed)
		}
		if p.Unread {
			what = "no list"
		}
		if p.USD > 0 {
			price = fmt.Sprintf("$%.2f", p.USD)
		}
		parts = append(parts, fmt.Sprintf("%d: %s, %s", i+1, what, price))
	}
	return "Passes: " + strings.Join(parts, "; ")
}
