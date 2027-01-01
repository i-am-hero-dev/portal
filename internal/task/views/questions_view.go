package views

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/release"
	releaseviews "iamhero.dev/internal/release/views"
	"iamhero.dev/internal/task/model"
)

// QuestionsData feeds the Questions block of the task page: open questions
// first (each with its accept / answer forms), answered ones after.
type QuestionsData struct {
	// Replaced names, for a decision, the question whose answer stands instead.
	Replaced map[string]string
	// Again names, for a closed question, the one that asks it anew; Merged are the
	// closed ones whose pull request is merged; Closed: the task is done or cancelled.
	Again  map[string]string
	Merged map[string]bool
	// Blocked says of an open one why its merge cannot be accepted now.
	Blocked  map[string]string
	Closed   bool
	TaskID   string
	Open     []model.Question
	Answered []model.Question
	// Moot are the questions that were closed because they no longer apply:
	// shown dim under the decisions, never counted as one.
	Moot []model.Question
	// Project and Release are for the open questions that ask to approve
	// commits; Release is nil when there is none.
	Project, Key string
	Release      *release.State
}

// commits are what the open question q asks to approve, nil when nothing.
func (d *QuestionsData) commits(q *model.Question) *releaseviews.TaskView {
	if d.Release == nil || len(q.Commits) == 0 {
		return nil
	}
	return &releaseviews.TaskView{TaskID: d.TaskID, TaskKey: d.Key, ProjectID: d.Project, State: d.Release, Question: q.ID, Asked: q.Commits}
}

// acceptText is the accept button of a question: its label, the name a screen
// reader hears, what it asks once more, and a note under it.
type acceptText struct {
	label, aria, confirm, note string
	asIs                       bool // the label holds a version: no capitals
	row                        any  // data-row-action, nil for none
}

// more is what the button's class gets on top.
func (a *acceptText) more() string {
	if a.asIs {
		return " !normal-case"
	}
	return ""
}

// accept describes the button; ok is false when there is nothing to press: the
// commits are not known now, or each needs a decision of its own.
func (d *QuestionsData) accept(q *model.Question) (a acceptText, ok bool) {
	a = acceptText{label: "ACCEPT", aria: "Accept the recommendation for " + q.ID}
	if p := q.Publish; p != nil {
		a.label, a.asIs = "PUBLISH "+p.Version, true
		// A list of its own: Enter on another question's button does not move the
		// focus here, where a second Enter would publish.
		a.row = "publish-" + q.ID
		a.aria = a.label + " of " + p.Repo + " and accept the recommendation for " + q.ID
		a.note = "One press is enough. iamhero first checks the commit for anything private, then tags it; you run nothing. An answer in your own words publishes nothing."
		return a, true
	}
	if len(q.Commits) == 0 {
		return a, true
	}
	v := d.commits(q)
	if v == nil {
		a.note = "The release state could not be read, so nothing can be approved here now. Reload the page."
		return a, false
	}
	n, apart := len(v.Pending()), v.Apart()
	if n == 0 && apart > 0 {
		a.note = "None of them waits only for a review. Press Approve at the commits you want to ship; clear a hold first. ACCEPT appears when none is left to decide. Or write your own answer."
		return a, false
	}
	switch {
	case n == 1:
		a.label = "APPROVE 1 COMMIT"
	case n > 1:
		a.label = fmt.Sprintf("APPROVE %d COMMITS", n)
	}
	if n > 0 {
		a.aria = a.label + " and accept the recommendation for " + q.ID
		a.confirm = a.label + " for release? They may then ship without an ok review."
		a.note = "The button approves for release, whatever else the recommendation says."
	}
	if n == 1 {
		a.confirm = a.label + " for release? It may then ship without an ok review."
	}
	if apart > 0 {
		a.note += fmt.Sprintf(" It leaves out %d that you decide above: sent back, on hold or not known.", apart)
	}
	if r := v.Ready(); r > 0 {
		a.note = strings.TrimSpace(a.note + fmt.Sprintf(" No approval is needed for %d of them: nothing holds them.", r))
	}
	return a, true
}

// pending are the commits this page offers to approve in q. Each answer form
// sends them back, so a yes approves these and no others.
func (d *QuestionsData) pending(q *model.Question) []string {
	if v := d.commits(q); v != nil {
		return v.Pending()
	}
	return nil
}

// NewQuestionsData splits a task's questions into open and answered, each
// in the order asked.
func NewQuestionsData(t *model.Task) QuestionsData {
	d := QuestionsData{TaskID: t.ID.Hex(), Project: t.ProjectID.Hex(), Key: t.Key, Replaced: map[string]string{},
		Again: map[string]string{}, Merged: map[string]bool{}, Blocked: map[string]string{}, Closed: model.IsClosed(t.Status)}
	for i := range t.Questions {
		switch q := t.Questions[i]; {
		case q.InTriage(), q.Returned():
			// Not the owner's (yet): neither a question for them nor a decision.
		case q.Open():
			d.Open = append(d.Open, q)
		case q.AnsweredWith == model.AnswerMoot:
			d.Moot = append(d.Moot, q)
			if again := t.AskedAgainAs(q.ID); again != "" {
				d.Again[q.ID] = again
			}
		default:
			d.Answered = append(d.Answered, q)
			if by := t.ReplacedBy(&q); by != "" {
				d.Replaced[q.ID] = by
			}
		}
	}
	return d
}

// askable: ASK ME AGAIN is there for q, which two models closed.
func (d *QuestionsData) askable(q *model.Question) bool {
	return !d.Closed && !d.Merged[q.ID] && d.Again[q.ID] == ""
}

func againURL(taskID, qid string) string { return "/tasks/" + taskID + "/questions/" + qid + "/again" }

// Empty: the task has no questions; the block renders as an empty anchor
// that still refreshes when an agent asks one.
func (d *QuestionsData) Empty() bool { return len(d.Open)+len(d.Answered)+len(d.Moot) == 0 }

// countLine is the count next to the Questions header (answered ones are
// counted in the Decisions header).
func (d *QuestionsData) countLine() string { return fmt.Sprintf("%d open", len(d.Open)) }

// questionsSkip holds the push while the owner types an answer.
var questionsSkip = skipWhile("task-panel-questions task-changed", "busy", "#task-questions")

func questionsTriggers(taskID string) string {
	return fieldTriggers("questions", taskID)
}

// asksForCommits: the button counts the commits that wait, so a change of the
// release redraws the block too.
func (d *QuestionsData) asksForCommits() bool {
	return slices.ContainsFunc(d.Open, func(q model.Question) bool { return len(q.Commits) > 0 })
}

func (d *QuestionsData) triggers() string {
	if d.asksForCommits() {
		return questionsTriggers(d.TaskID) + ", release-changed-" + d.Project + " from:body"
	}
	return questionsTriggers(d.TaskID)
}

func (d *QuestionsData) skip() string {
	if d.asksForCommits() {
		return skipWhile("task-panel-questions task-changed release-changed", "busy", "#task-questions")
	}
	return questionsSkip
}

func answerURL(taskID, qid string) string {
	return "/tasks/" + taskID + "/questions/" + qid + "/answer"
}

// decisionMeta is the small line under a decision: who answered, how, who
// asked or recorded it, and when.
func decisionMeta(q *model.Question) string {
	var who string
	recorder := cmp.Or(q.RecordedBy, q.AskedBy)
	switch q.AnsweredWith {
	case model.AnswerRecommended:
		who = "owner accepted the recommendation · asked by " + q.AskedBy
	case model.AnswerMoot:
		if who = q.ClosedBy(); who == "" {
			return "closed by the system, no longer needed"
		}
		who += " · recorded by " + recorder
	case model.AnswerChat:
		who = "owner, in chat · recorded by " + recorder
	case model.AnswerAgreed:
		who = "you were not asked"
		if q.WasOpen() {
			who = "closed without your answer"
		}
		who += " · agreed by " + q.Models() + " · recorded by " + recorder
	default:
		who = "owner answered · asked by " + q.AskedBy
	}
	if q.AnsweredAt == nil {
		return who
	}
	return who + " · " + q.AnsweredAt.UTC().Format("2006-01-02 15:04") + " UTC"
}

func handsLabel(q *model.Question) string {
	if q.Disputed() {
		return "the models disagree, it needs your yes:"
	}
	return "only you can give:"
}

func ownPlaceholder(q *model.Question) string {
	if q.OwnerHands != "" && q.Publish == nil && !q.Disputed() {
		return "never the secret: say where"
	}
	if q.Recommended != "" {
		return "or write your own answer"
	}
	return "your answer"
}

// qDomID is an element id of one question; the task id keeps it unique on
// any page that could show several tasks.
func qDomID(prefix, taskID, qid string) string { return prefix + "-" + taskID + "-" + qid }

// questionsChip is the header chip that opens the right column below 1280px.
func questionsChip(n int) string {
	if n == 1 {
		return "1 QUESTION"
	}
	return fmt.Sprintf("%d QUESTIONS", n)
}

func shortSHA(sha string) string { return sha[:min(len(sha), 8)] }
