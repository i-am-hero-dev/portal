package model

import (
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// AnswersReport names the report that Task.LastAnswers come from; a zero ID: from none.
type AnswersReport struct {
	ID bson.ObjectID `bson:"id"`
	At time.Time     `bson:"at"`
}

// AnswersFrom names the report that the answers of a task come from, for one from before it
// kept that; latest is its newest report with answers, nil without one. When that says
// something else than the task shows, the report is not known: one that no comment has, so
// that no later report is taken for it.
func (t *Task) AnswersFrom(latest *Comment) AnswersReport {
	if latest != nil && len(ChangedAnswers(t.LastAnswers, latest.Report.Scenarios)) == 0 {
		return AnswersReport{ID: latest.ID, At: latest.CreatedAt}
	}
	return AnswersReport{ID: bson.NewObjectID()}
}

// AnswersStep is one write of the answers of a task: the answers, the report they come
// from, and which verdicts of the owner go to the history because they were about answers
// that this step takes away.
type AnswersStep struct {
	Answers []ScenarioResult
	By      string
	Report  AnswersReport
	// ArchiveAll moves every verdict there is at the write, else those on Archive go.
	ArchiveAll bool
	Archive    []string
}

// StepTo is the step from the answers on the task to answers, whose report is the newest
// one that answers scenarios, nil without one. comments are all of the task. Whoever writes
// first does the step; for the writers after it the report is the same, and no verdict moves.
func (t *Task) StepTo(answers []ScenarioResult, report *Comment, comments []*Comment) AnswersStep {
	step := AnswersStep{Answers: answers}
	if report != nil {
		step.Report = AnswersReport{ID: report.ID, At: report.CreatedAt}
	}
	was := t.AnswersReport
	if was == nil && len(t.LastAnswers) == 0 {
		was = &AnswersReport{}
	}
	switch {
	case was == nil:
		step.Archive = t.outdatedVerdicts(report)
	case was.ID == step.Report.ID:
	case report != nil && (was.ID.IsZero() || report.CreatedAt.After(was.At) || slices.ContainsFunc(comments, func(c *Comment) bool { return c.ID == was.ID })):
		step.ArchiveAll = true // new answers to judge, also when they read the same
	default: // the report on the task was deleted
		step.Archive = takenAway(t.LastAnswers, answers, report)
	}
	return step
}

// takenAway are the scenarios whose answer came from a report and is another one now, and
// those that only the older report, which is the newest again, answers. What a review
// answered is not among them.
func takenAway(was, now []ScenarioResult, report *Comment) []string {
	return slices.DeleteFunc(ChangedAnswers(was, now), func(id string) bool {
		of := func(a ScenarioResult) bool { return a.ID == id } //nolint:gocritic // a few answers
		if i := slices.IndexFunc(was, of); i >= 0 {
			return was[i].By != ""
		}
		return report == nil || !slices.ContainsFunc(report.Report.Scenarios, of)
	})
}

// outdatedVerdicts serves a task whose answers were stored before it kept their report, all
// of them from a report: a verdict from before the newest report, or on an answer that
// reads otherwise there, is not about it.
func (t *Task) outdatedVerdicts(report *Comment) []string {
	var now []ScenarioResult
	if report != nil {
		now = report.Report.Scenarios
	}
	out := ChangedAnswers(t.LastAnswers, now)
	for i := range t.Verdicts {
		if v := &t.Verdicts[i]; report != nil && !v.At.After(report.CreatedAt) && !slices.Contains(out, v.ID) {
			out = append(out, v.ID)
		}
	}
	return out
}
