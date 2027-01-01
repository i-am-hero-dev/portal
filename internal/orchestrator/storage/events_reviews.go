package storage

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// waitsForReviewer returns the key of a task in review that nobody reviews and
// whose last hand-over has no ok, the one that was handed over first; "" when
// there is none or the session reviews something already. A task with an open
// question waits for the owner, but a commit of it still needs its review: it
// holds the release. A task handed over after ended, the end of the session's
// turn, has an event of its own. One that a run was already told of with this
// session is left out too: that run saw both and may have had a reason, such as
// a reviewer of the author's model.
func (e *Events) waitsForReviewer(ctx context.Context, q *orchestrator.EventQuery, sessionID string, ended time.Time) (string, error) {
	going := bson.D{{Key: "$gt", Value: q.Until}}
	busy, err := e.any(ctx, e.tasks, bson.D{{Key: "reviewHold.sessionID", Value: sessionID}, {Key: "reviewHold.expiresAt", Value: going}, {Key: "deletedAt", Value: nil}})
	if err != nil || busy {
		return "", err
	}
	tasks, err := find[taskmodel.Task](ctx, e.tasks, append(here(q.ProjectID),
		bson.E{Key: opOr, Value: bson.A{
			bson.D{{Key: "status", Value: taskmodel.StatusReview}}, bson.D{{Key: "status", Value: taskmodel.StatusHold}, {Key: "heldFrom", Value: taskmodel.StatusReview}},
		}}, bson.E{Key: "reviewHold.expiresAt", Value: bson.D{{Key: "$not", Value: going}}},
	), "key", "status", "statusHistory", "questions")
	if err != nil {
		return "", err
	}
	keys, _, _, err := e.withoutOK(ctx, tasks, onlyCommitsCount)
	if err != nil {
		return "", err
	}
	waiting := tasks[:0]
	for i := range tasks {
		if keys[tasks[i].Key] && handedOver(&tasks[i]).Before(ended) {
			waiting = append(waiting, tasks[i])
		}
	}
	slices.SortStableFunc(waiting, func(a, b taskmodel.Task) int { return handedOver(&a).Compare(handedOver(&b)) })
	for i := range waiting {
		t := &waiting[i]
		known, kerr := e.reviewedOrTold(ctx, q, t, sessionID)
		if kerr != nil {
			return "", kerr
		}
		if !known {
			return t.Key, nil
		}
	}
	return "", nil
}

// onlyCommitsCount: a task on hold, or with a question to the owner, needs a
// review only when it has a commit, which holds the release.
func onlyCommitsCount(t *taskmodel.Task) bool {
	w := taskmodel.NewReviewWait(t, nil, nil)
	return t.Status == taskmodel.StatusHold || w != nil && w.Owner
}

// reviewedOrTold: a review that iamhero started itself goes on, which sets no
// hold on the task, or a run before this look was told that t waits and the
// session is free.
func (e *Events) reviewedOrTold(ctx context.Context, q *orchestrator.EventQuery, t *taskmodel.Task, sessionID string) (bool, error) {
	going, err := e.any(ctx, e.agentRuns, bson.D{
		{Key: fieldTask, Value: t.ID}, {Key: fieldReview, Value: bson.D{{Key: "$ne", Value: nil}}}, {Key: fieldRunState, Value: bson.D{{Key: opIn, Value: runnermodel.LiveStates}}},
	})
	if err != nil || going {
		return going, err
	}
	since, err := e.newestWork(ctx, t)
	if err != nil {
		return false, err
	}
	return e.any(ctx, e.own, bson.D{
		{Key: fieldProject, Value: q.ProjectID}, {Key: "through", Value: bson.D{{Key: "$gt", Value: since}, {Key: "$lte", Value: q.Since}}},
		{Key: "log.woke", Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: "kind", Value: model.EventReviewer}, {Key: fieldTaskKey, Value: t.Key}, {Key: "who", Value: sessionID}}}}},
	})
}

// newestWork is when t was handed over, or when its open pull request was pushed
// to after that.
func (e *Events) newestWork(ctx context.Context, t *taskmodel.Task) (time.Time, error) {
	at := handedOver(t)
	recs, err := find[deliverymodel.Delivery](ctx, e.deliveries, bson.D{{Key: "taskID", Value: t.ID}, {Key: "prs.state", Value: deliverymodel.PROpen}}, fieldTaskKey, "prs", "branches")
	if err != nil {
		return at, err
	}
	for i := range recs {
		for _, pr := range recs[i].OwnPRs() {
			for _, b := range recs[i].Branches {
				if b.LastSHA == pr.HeadSHA && b.At.After(at) {
					at = b.At
				}
			}
		}
	}
	return at, nil
}

func handedOver(t *taskmodel.Task) (at time.Time) {
	for i := range t.StatusHistory {
		if c := &t.StatusHistory[i]; c.To == taskmodel.StatusReview && c.ChangedAt.After(at) {
			at = c.ChangedAt
		}
	}
	return at
}

// withoutOK returns the keys of the tasks whose last reported commit, or the head
// of an open pull request, has no ok. One that has neither is left out when onlyCommits says so: it holds no
// release. noCommit are those of them that have neither.
func (e *Events) withoutOK(ctx context.Context, tasks []taskmodel.Task, onlyCommits func(*taskmodel.Task) bool) (bare, noCommit, reportOnly map[string]bool, err error) {
	if len(tasks) == 0 {
		return nil, nil, nil, nil
	}
	ids := make([]bson.ObjectID, len(tasks))
	for i := range tasks {
		ids[i] = tasks[i].ID
	}
	rows, err := findWith[taskmodel.Comment](ctx, e.comments, bson.D{
		{Key: fieldTask, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "deletedAt", Value: nil},
		{Key: opOr, Value: bson.A{bson.D{{Key: fieldReview, Value: bson.D{{Key: "$ne", Value: nil}}}}, bson.D{{Key: "report.state", Value: taskmodel.ReportReadyForReview}}, bson.D{{Key: "report.commits.0", Value: bson.D{{Key: opExists, Value: true}}}}}},
	}, options.Find().SetSort(bson.D{{Key: fieldCreated, Value: 1}}), fieldTask, fieldCreated, "authorID", "authorType", fieldReview, "report", "mergedFrom")
	if err != nil {
		return nil, nil, nil, err
	}
	rows = decidingHere(rows)
	recs, err := find[deliverymodel.Delivery](ctx, e.deliveries, bson.D{{Key: "taskID", Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "prs.state", Value: deliverymodel.PROpen}}, "taskID", fieldTaskKey, "prs")
	if err != nil {
		return nil, nil, nil, err
	}
	heads := map[bson.ObjectID][]string{}
	for i := range recs {
		for _, pr := range recs[i].OwnPRs() {
			heads[recs[i].TaskID] = append(heads[recs[i].TaskID], pr.HeadSHA)
		}
	}
	of := map[bson.ObjectID][]*taskmodel.Comment{}
	commits := map[bson.ObjectID]bool{}
	for i := range rows {
		c := &rows[i]
		of[c.TaskID] = append(of[c.TaskID], c)
		commits[c.TaskID] = commits[c.TaskID] || c.Report != nil && len(c.Report.Commits) > 0
	}
	bare, noCommit, reportOnly = map[string]bool{}, map[string]bool{}, map[string]bool{}
	for i := range tasks {
		id, only := tasks[i].ID, onlyCommits(&tasks[i])
		// A report needs a verdict of its own, also when the commits before it have their ok.
		unread := !only && tasks[i].Status == taskmodel.StatusReview && len(heads[id]) == 0 && taskmodel.UnreadReport(of[id]) != nil
		if unread || (commits[id] || len(heads[id]) > 0 || !only) && !taskmodel.OKStandsOn(of[id], heads[id]) {
			bare[tasks[i].Key], noCommit[tasks[i].Key] = true, !commits[id] && len(heads[id]) == 0
			reportOnly[tasks[i].Key] = len(heads[id]) == 0 && taskmodel.ReportToReview(of[id]) != nil
		}
	}
	return bare, noCommit, reportOnly, nil
}

// decidingHere drops the verdicts that a merge brought from another task and orders the rest
// by when they were decided: a hosted run publishes its comment later.
func decidingHere(rows []taskmodel.Comment) []taskmodel.Comment {
	rows = slices.DeleteFunc(rows, func(c taskmodel.Comment) bool { return c.ImportedVerdict() }) //nolint:gocritic // a few
	for i := range rows {
		rows[i].DateByDecision()
	}
	slices.SortStableFunc(rows, func(a, b taskmodel.Comment) int { return a.CreatedAt.Compare(b.CreatedAt) }) //nolint:gocritic // a few
	return rows
}
