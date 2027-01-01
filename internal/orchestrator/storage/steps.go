package storage

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
)

// Steps implements orchestrator.WorkEvents.
func (e *Events) Steps(ctx context.Context, tasks []*taskmodel.Task) (map[bson.ObjectID]orchestrator.Step, error) {
	out := map[bson.ObjectID]orchestrator.Step{}
	if len(tasks) == 0 {
		return out, nil
	}
	ids, rows := make([]bson.ObjectID, len(tasks)), make([]taskmodel.Task, len(tasks))
	for i, t := range tasks {
		ids[i], rows[i] = t.ID, *t
	}
	texts, err := e.textsBack(ctx, rows)
	if err != nil {
		return nil, err
	}
	for id, back := range texts {
		if back {
			out[id] = orchestrator.StepText
		}
	}
	recs, err := e.records.OpenPRsOf(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read the open pull requests of the tasks: %w", err)
	}
	if len(recs) == 0 {
		return out, nil
	}
	said, err := e.reviewsAndReports(ctx, ids)
	if err != nil {
		return nil, err
	}
	backs, err := e.standingBacks(ctx, tasks)
	if err != nil {
		return nil, err
	}
	of := map[bson.ObjectID][]*taskmodel.Comment{}
	for i := range said {
		of[said[i].TaskID] = append(of[said[i].TaskID], &said[i])
	}
	for i := range recs {
		open := recs[i].OwnPRs()
		if len(open) == 0 {
			continue
		}
		// Without a standing back or an ok of its head it is a task to start: the limit holds it.
		if backs[recs[i].TaskID] != nil {
			out[recs[i].TaskID] = orchestrator.StepOpenPR
		}
		key, verdicts := recs[i].TaskKey, []release.Verdict{}
		for _, c := range of[recs[i].TaskID] {
			if c.Review != nil {
				verdicts = append(verdicts, release.VerdictOf(key, c))
			}
		}
		// The rule of the merge gate. A head that moved since the ok is not approved, also
		// when an earlier one was sent back for a conflict or a check.
		if slices.ContainsFunc(open, func(p *deliverymodel.PR) bool {
			return p.HeadSHA != "" && release.JudgeHead(key, p.HeadSHA, verdicts) == nil
		}) {
			out[recs[i].TaskID] = orchestrator.StepApproved
		}
	}
	return out, nil
}

// OpenPulls implements orchestrator.WorkEvents.
func (e *Events) OpenPulls(ctx context.Context, projectID bson.ObjectID) (int, error) {
	recs, err := e.records.WithOpenPRs(ctx, projectID)
	if err != nil {
		return 0, fmt.Errorf("read the open pull requests of the project: %w", err)
	}
	seen := map[string]bool{}
	for i := range recs {
		for _, p := range recs[i].PRs {
			if p.State == deliverymodel.PROpen {
				seen[strings.ToLower(p.Repo)+"#"+strconv.Itoa(p.Number)] = true
			}
		}
	}
	return len(seen), nil
}
