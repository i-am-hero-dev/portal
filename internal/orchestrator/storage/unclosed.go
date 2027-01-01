package storage

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// maxScenarioIDs is how many scenarios the text of one task names.
const maxScenarioIDs = 3

// passingCheck is missing when a production check ran and failed.
const passingCheck = "a production check that passes"

// windowEnded is when the time to measure something on production was over, zero
// while it goes on or when the task never waited for one.
func windowEnded(t *taskmodel.Task, at time.Time) time.Time {
	h := t.HeldBy
	if h == nil || h.Kind != taskmodel.HeldWindow || h.Until == nil || h.Until.After(at) {
		return time.Time{}
	}
	return *h.Until
}

// windowOpen: the time to measure something on production goes on.
func windowOpen(t *taskmodel.Task, at time.Time) bool {
	h := t.HeldBy
	return h != nil && h.Kind == taskmodel.HeldWindow && h.Until != nil && h.Until.After(at)
}

// waitsOn: a task with its ok waits for something that a session cannot do now,
// or a session has it for a step that is left.
// While a pull request is open the merge comes first: it is given the time that checks
// and a merge take. After it a production check is waited for until it ran or its time
// is over. One that failed on the deployed merge is no wait, but for a measuring window.
func waitsOn(b *board, t *taskmodel.Task) bool {
	if t.Status == taskmodel.StatusHold || b.blocked[t.ID] || b.parents[t.ID] || t.Claim.ActiveAt(b.q.At) || t.Assignment.ActiveAt(b.q.At) {
		return true
	}
	w := taskmodel.NewReviewWait(t, nil, nil)
	if d := b.pulls[t.ID]; d != nil && (w == nil || !w.Owner) {
		missing, since := mergeStands(d)
		return missing == "" || since.After(b.q.At.Add(-patience))
	}
	if w != nil && w.Owner {
		return true
	}
	d := b.merged[t.ID]
	left := checkLeft(d, t)
	if w == nil && !left {
		return waitsForMarker(b, t)
	}
	// No deploy starts the check of a task whose merge is not on record, and one that ran
	// and failed is not run again by itself: a session or the owner has to act on both.
	if left && !windowOpen(t, b.q.At) && (d == nil || prodFailed(d, t)) {
		return false
	}
	missing, _ := notChecked(d, t, b.q.At)
	return missing == "" && windowEnded(t, b.q.At).IsZero()
}

// prodFailed: a production scenario has a check since the merges were live, and it did
// not pass. Only an accepted one needs none, as in NeedsProdCheck: a rejected one does.
func prodFailed(d *deliverymodel.Delivery, t *taskmodel.Task) bool {
	from, deployed := d.CheckedFrom()
	if !deployed {
		return false
	}
	for i := range t.Scenarios {
		sc := &t.Scenarios[i]
		if v := t.VerdictOf(sc.ID); sc.Tag != "prod" || v != nil && v.Verdict == taskmodel.VerdictAccepted {
			continue
		}
		if c := t.ProdCheckOf(sc.ID); c != nil && !c.Pass && !c.At.Before(from) {
			return true
		}
	}
	return false
}

// lacks completes the events of tasks that have their ok and were not closed:
// what is missing, as far as the stored data says, what the owner answered after
// the ok, and since when.
func (e *Events) lacks(ctx context.Context, b *board, unclosed map[bson.ObjectID]*model.Event) error {
	if len(unclosed) == 0 {
		return nil
	}
	ids := make([]bson.ObjectID, 0, len(unclosed))
	for id := range unclosed {
		ids = append(ids, id)
	}
	rows, err := findWith[taskmodel.Comment](ctx, e.comments, bson.D{
		{Key: fieldTask, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "deletedAt", Value: nil},
		{Key: "review.verdict", Value: bson.D{{Key: opExists, Value: true}}}, {Key: "review.foreign", Value: bson.D{{Key: "$ne", Value: true}}},
	}, options.Find().SetSort(bson.D{{Key: fieldCreated, Value: 1}}), fieldTask, fieldCreated, "review.verdict", "review.reviewerUnknown")
	if err != nil {
		return err
	}
	of := map[bson.ObjectID][]taskmodel.Comment{}
	for i := range rows {
		of[rows[i].TaskID] = append(of[rows[i].TaskID], rows[i])
	}
	for i := range b.tasks {
		t := &b.tasks[i]
		ev := unclosed[t.ID]
		if ev == nil {
			continue
		}
		var missing, facts []string
		since := func(at time.Time) {
			if at.After(ev.At) {
				ev.At = at // a run that was told of the task before does not know this
			}
		}
		pulls := b.pulls[t.ID]
		other := pulls != nil // something a session can do besides waiting for the deploy
		if pulls != nil {
			merge, at := mergeStands(pulls)
			missing = append(missing, merge)
			since(at)
		}
		if ended := windowEnded(t, b.q.At); !ended.IsZero() && !judgedSince(of[t.ID], ended) {
			missing = append(missing, "a measurement: its window on production ended at "+ended.UTC().Format("2006-01-02 15:04 UTC")+" and no verdict came since")
			since(ended)
			other = true
		}
		if open := openManual(t, b.checked[t.ID]); len(open) > 0 {
			missing = append(missing, "a passing answer to manual scenario "+strings.Join(open, ", "))
			other = true
		}
		if why, at := notChecked(b.merged[t.ID], t, b.q.At); why != "" {
			missing = append(missing, why)
			since(at)
			if pulls == nil && prodFailed(b.merged[t.ID], t) {
				missing = append(missing, passingCheck) // of another scenario, which did run
			}
		} else if why := noMarker(b.merged[t.ID], b.q.At); why != "" && b.toDeploy[t.ID] {
			missing = append(missing, why)
			since(b.merged[t.ID].MarkerDue())
		} else if pulls == nil && checkLeft(b.merged[t.ID], t) {
			missing = append(missing, passingCheck)
		}
		if len(missing) > 0 {
			facts = append(facts, "Missing is "+strings.Join(missing, ", and "))
		}
		if answered, last := answersSince(t, of[t.ID]); len(answered) > 0 {
			word := "answer "
			if len(answered) > 1 {
				word = "answers "
			}
			facts = append(facts, "The owner "+word+strings.Join(answered, ", ")+" came after the ok")
			since(last)
			other = true
		}
		ev.Detail, ev.DeployOnly = strings.Join(facts, ". "), b.toDeploy[t.ID] && !other
		// One entry in missing is the merge then; anything else in it is a step for somebody.
		ev.ChecksOnly = pulls != nil && len(missing) == 1 && len(facts) == 1 && checksRun(pulls, b.q.At)
	}
	return nil
}

func judgedSince(comments []taskmodel.Comment, at time.Time) bool {
	return slices.ContainsFunc(comments, func(c taskmodel.Comment) bool { return c.Review != nil && c.CreatedAt.After(at) }) //nolint:gocritic // a few short rows
}

// openManual names the manual scenarios without the yes of the owner and without a pass
// in the last answers. One of checked is left to another task while nobody answered it.
func openManual(t *taskmodel.Task, checked []string) []string {
	var out []string
	for i := range t.Scenarios {
		sc := &t.Scenarios[i]
		v := t.VerdictOf(sc.ID)
		if sc.Tag != "manual" || sc.AddedDuringWork || v != nil && v.Verdict == taskmodel.VerdictAccepted {
			continue
		}
		if v == nil && slices.Contains(checked, sc.ID) && !slices.ContainsFunc(t.LastAnswers, func(a taskmodel.ScenarioResult) bool { return a.ID == sc.ID && a.Result != "not_run" }) { //nolint:gocritic // a few answers
			continue
		}
		passed := v == nil && slices.ContainsFunc(t.LastAnswers, func(a taskmodel.ScenarioResult) bool { return a.ID == sc.ID && a.Result == "pass" }) //nolint:gocritic // a few answers
		if !passed {
			out = append(out, sc.ID)
		}
	}
	return firstIDs(out)
}

// firstIDs are the first maxScenarioIDs of the ids and the number of the rest.
func firstIDs(ids []string) []string {
	if more := len(ids) - maxScenarioIDs; more > 0 {
		return append(ids[:maxScenarioIDs:maxScenarioIDs], fmt.Sprintf("%d more", more))
	}
	return ids
}

// answersSince names the questions that the owner answered after the last ok that
// counts, and
// when the last of these answers came. What an answer asks for is not judged
// here: it is free text, and the run reads it. Questions that the system closed or
// two models settled have no answer of the owner.
func answersSince(t *taskmodel.Task, comments []taskmodel.Comment) (ids []string, last time.Time) {
	var ok time.Time
	for i := range comments { // the oldest first
		if c := &comments[i]; c.Review != nil && c.Review.Accepts() {
			ok = c.CreatedAt
		}
	}
	if ok.IsZero() {
		return nil, time.Time{}
	}
	for i := range t.Questions {
		q := &t.Questions[i]
		if q.AnsweredAt == nil || !q.AnsweredAt.After(ok) || q.AnsweredWith == taskmodel.AnswerMoot || q.AnsweredWith == taskmodel.AnswerAgreed {
			continue
		}
		ids = append(ids, q.ID)
		if q.AnsweredAt.After(last) {
			last = *q.AnsweredAt
		}
	}
	return ids, last
}
