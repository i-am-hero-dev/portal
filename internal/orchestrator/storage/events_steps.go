package storage

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
)

// ofSteps: checks, builds and deploys of the default branch that failed. One
// that worked at a later head needs nobody; at the same commit it takes the place
// of the failure. An old commit that ends well later says nothing about a newer.
// A tag or one of releasemodel.RunsBack of a later head counts only when it is
// not older than the failure: after a hold or a rollback an earlier commit has its
// turn again. A failure whose next attempt is not confirmed yet still counts.
func (e *Events) ofSteps(ctx context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
	project := bson.E{Key: fieldProject, Value: q.ProjectID}
	rows, err := find[releasemodel.Step](ctx, e.steps, bson.D{project, {Key: "seenAt", Value: during(q)}, {Key: "$or", Value: bson.A{bson.D{{Key: "failed", Value: true}}, bson.D{{Key: "failedBefore", Value: true}}}}}, "name", "sha", "at", "seenAt", "log", "failures", "moreFailures", "conclusion")
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	lines, err := find[releasemodel.Line](ctx, e.lines, bson.D{project}, "heads")
	if err != nil {
		return nil, err
	}
	var heads []string
	if len(lines) > 0 {
		heads = lines[0].Heads
	}
	var out []model.Event
	for i := range rows {
		st, mended := &rows[i], false
		if st.WaitsForPerson() {
			continue
		}
		var later []string
		if at := slices.Index(heads, st.SHA); at >= 0 {
			later = heads[at+1:]
		}
		if st.Name == releasemodel.StepTag {
			mended, err = e.tagged(ctx, project, st, later)
		} else if len(later) > 0 {
			mended, err = e.any(ctx, e.steps, append(atLater(project, st, later), bson.E{Key: "failed", Value: false}, bson.E{Key: "conclusion", Value: bson.D{{Key: "$ne", Value: releasemodel.NotConfirmed}}}))
		}
		if err == nil && !mended && st.Log != "" && len(later) > 0 {
			// It was told when its log was read, maybe after the failure of a newer commit.
			mended, err = e.any(ctx, e.steps, append(atLater(project, st, later), bson.E{Key: "failed", Value: true}))
		}
		if err != nil {
			return nil, err
		}
		if !mended {
			out = append(out, model.Event{Kind: model.EventFailed, At: st.SeenAt, SHA: st.SHA, Detail: st.Name, Log: st.Log, Failures: st.Failures, MoreFailures: st.More})
		}
	}
	return out, nil
}

// atLater finds the steps of st's name at later heads that say something about st: of
// those that can run for an earlier commit again (RunsBack) only one that is not older.
func atLater(project bson.E, st *releasemodel.Step, later []string) bson.D {
	q := bson.D{project, {Key: "name", Value: st.Name}, {Key: "sha", Value: bson.D{{Key: opIn, Value: later}}}}
	if slices.Contains(releasemodel.RunsBack(), st.Name) {
		q = append(q, bson.E{Key: "at", Value: bson.D{{Key: "$gte", Value: st.At}}})
	}
	return q
}

// tagged reports whether the commit of the failed tag has it all the same, or a
// later head got one since. A tag that only its run shows counts (release.ProveTag).
func (e *Events) tagged(ctx context.Context, project bson.E, failed *releasemodel.Step, later []string) (bool, error) {
	names := append([]string{releasemodel.StepTag}, releasemodel.TagRuns()...)
	shas := append([]string{failed.SHA}, later...)
	steps, err := find[releasemodel.Step](ctx, e.steps, bson.D{project, {Key: "sha", Value: bson.D{{Key: opIn, Value: shas}}}, {Key: "name", Value: bson.D{{Key: opIn, Value: names}}}}, "name", "sha", "failed", "at")
	if err != nil {
		return false, err
	}
	of := map[string][]releasemodel.Step{}
	for i := range steps {
		of[steps[i].SHA] = append(of[steps[i].SHA], steps[i])
	}
	for _, commit := range of {
		release.ProveTag("", commit)
		if slices.ContainsFunc(commit, func(s releasemodel.Step) bool {
			return s.Name == releasemodel.StepTag && !s.Failed && !s.At.Before(failed.At)
		}) {
			return true, nil
		}
	}
	return false, nil
}

// nextStep is when the orchestrator is told of a failure whose log is still being read,
// zero when none waits.
func (e *Events) nextStep(ctx context.Context, projectID bson.ObjectID, after time.Time) (time.Time, error) {
	rows, err := findWith[releasemodel.Step](ctx, e.steps, bson.D{
		{Key: fieldProject, Value: projectID}, {Key: "seenAt", Value: bson.D{{Key: "$gt", Value: after}}}, {Key: "failed", Value: true},
	}, options.Find().SetSort(bson.D{{Key: "seenAt", Value: 1}}).SetLimit(1), "seenAt")
	if err != nil || len(rows) == 0 {
		return time.Time{}, err
	}
	return rows[0].SeenAt, nil
}
