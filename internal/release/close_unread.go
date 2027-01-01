package release

import (
	"slices"
	"strings"
	"time"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Unread says why iamhero may not close the task by itself although the rule of closing
// is kept: something came after the last ok and the last hand-over that a session has to
// read first. An answer of the owner may ask for more work, and a measurement or another
// wait that was put on by hand has a result. An orchestrator reads it and closes then.
func Unread(f *CloseFacts) []string {
	var acted time.Time
	for i := range f.Verdicts {
		if v := &f.Verdicts[i]; v.OK && !v.Void() && v.At.After(acted) {
			acted = v.At
		}
	}
	if f.HandOver != nil && f.HandOver.CreatedAt.After(acted) {
		acted = f.HandOver.CreatedAt
	}
	var why []string
	var answered []string
	for i := range f.Task.Questions {
		q := &f.Task.Questions[i]
		if q.AnsweredAt == nil || q.AnsweredAt.Before(acted) || f.onlyAskedToMerge(q) ||
			q.AnsweredWith == taskmodel.AnswerMoot || q.AnsweredWith == taskmodel.AnswerAgreed {
			continue
		}
		answered = append(answered, q.ID)
	}
	if len(answered) > 0 {
		why = append(why, "the owner answered "+strings.Join(answered, ", ")+" after the last ok, read what it asks for")
	}
	if h := f.Task.HeldBy; h != nil && slices.Contains([]string{taskmodel.HeldWindow, taskmodel.HeldDecision, taskmodel.HeldOther}, h.Kind) && !waitEnded(f.Task).Before(acted) {
		why = append(why, "it waited for "+h.Words()+", and nothing was reported or reviewed since")
	}
	return why
}

// onlyAskedToMerge: the owner accepted the merge as it was recommended, and it is made.
func (f *CloseFacts) onlyAskedToMerge(q *taskmodel.Question) bool {
	if q.MergePR == nil || q.AnsweredWith != taskmodel.AnswerRecommended || f.Delivery == nil {
		return false
	}
	p := f.Delivery.FindPR(q.MergePR.Repo, q.MergePR.Number)
	return p != nil && p.State == deliverymodel.PRMerged
}

// waitEnded is when the last hold of the task ended.
func waitEnded(t *taskmodel.Task) time.Time {
	var at time.Time
	if t.HeldBy.Until != nil {
		at = *t.HeldBy.Until
	}
	for i := range t.HeldLog {
		if c := &t.HeldLog[i]; c.Ended && c.At.After(at) {
			at = c.At
		}
	}
	if at.IsZero() { // not known: nothing says that somebody looked since
		return time.Unix(1<<40, 0)
	}
	return at
}
