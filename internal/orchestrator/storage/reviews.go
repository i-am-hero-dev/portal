package storage

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// Reviews implements orchestrator.RunFacts: it returns the reviews that iamhero ran
// for the project since a moment. One from before runs named their project counts
// when the orchestrator of the project had started a run on its task. It goes from the few
// reviews of the day to the runs on their tasks: a list of the runs would have
// to end somewhere, and an epic can be reviewed months after a subtask was done.
func (f *Facts) Reviews(ctx context.Context, projectID bson.ObjectID, since time.Time) ([]*runnermodel.Run, error) {
	all, err := f.reviewsSince(ctx, since)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	// A review of a commit is a run on the task itself; a review of an epic
	// names the subtasks it judges.
	ids, keys := bson.A{}, bson.A{}
	for i := range all {
		if !all[i].ReviewsEpic() {
			ids = append(ids, all[i].TaskID)
		}
		for _, key := range all[i].ReviewTasks {
			keys = append(keys, key)
		}
	}
	// The project stands outside of the $or: inside, MongoDB does not use the
	// indexes by task and reads every run of the tenant.
	runs, err := find[model.Run](ctx, f.own, bson.D{
		{Key: fieldProject, Value: projectID}, {Key: "role", Value: model.RoleExecutor},
		{Key: opOr, Value: bson.A{
			bson.D{{Key: fieldTask, Value: bson.D{{Key: opIn, Value: ids}}}}, bson.D{{Key: fieldTaskKey, Value: bson.D{{Key: opIn, Value: keys}}}},
		}},
	}, fieldTask, fieldTaskKey, "at")
	if err != nil {
		return nil, err
	}
	first := firstRuns(runs)
	var out []*runnermodel.Run
	for i := range all {
		of := all[i].ReviewPaidBy()
		if of == projectID || of.IsZero() && first.before(&all[i]) {
			out = append(out, &all[i])
		}
	}
	return out, nil
}

// ReviewPaidBy implements orchestrator.RunFacts.
func (f *Facts) ReviewPaidBy(ctx context.Context, runID bson.ObjectID) (bson.ObjectID, bool, error) {
	runs, err := find[runnermodel.Run](ctx, f.runs, bson.D{{Key: "_id", Value: runID}}, "reviewCommit.projectID", "reviewOf")
	if err != nil || len(runs) == 0 {
		return bson.ObjectID{}, false, err
	}
	of := runs[0].ReviewPaidBy()
	return of, !of.IsZero(), nil
}

// reviewsSince reads the reviews of the tenant that can have cost something
// since a moment. One read: most were both written and priced today, and a
// document costs more to decode than to find.
func (f *Facts) reviewsSince(ctx context.Context, since time.Time) ([]runnermodel.Run, error) {
	exists := bson.D{{Key: opExists, Value: true}}
	isReview := bson.E{Key: opOr, Value: bson.A{bson.D{{Key: fieldReview, Value: exists}}, bson.D{{Key: "reviewTasks", Value: exists}}, bson.D{{Key: "qa", Value: exists}}}}
	// Each way to be active names the tenant itself. With the tenant outside of
	// the $or MongoDB reads every run of the tenant.
	actives := activeSince(since)
	if tenant.Get(ctx) == "" { // WithTenant would read the reviews of everybody
		return nil, errx.Unauthorized("no tenant in the context")
	}
	ways := make(bson.A, 0, len(actives))
	for _, active := range actives {
		ways = append(ways, mg.WithTenant(ctx, append(active, isReview)))
	}
	cur, err := f.runs.Find(ctx, bson.D{{Key: opOr, Value: ways}}, options.Find().SetProjection(fieldsOnly(append([]string{fieldTask, "reviewTasks", "qa.sha", "reviewCommit.projectID", "reviewOf"}, costFields...))))
	if err != nil {
		return nil, fmt.Errorf("find the reviews of the day: %w", err)
	}
	var out []runnermodel.Run
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode the reviews of the day: %w", err)
	}
	return out, nil
}

// started is when the first run on each task began, by its id and by its key.
type started struct {
	byID  map[bson.ObjectID]time.Time
	byKey map[string]time.Time
}

func firstRuns(runs []model.Run) started {
	s := started{byID: map[bson.ObjectID]time.Time{}, byKey: map[string]time.Time{}}
	for i := range runs {
		r := &runs[i]
		if at, ok := s.byID[r.TaskID]; !ok || r.At.Before(at) {
			s.byID[r.TaskID] = r.At
		}
		if at, ok := s.byKey[r.TaskKey]; !ok || r.At.Before(at) {
			s.byKey[r.TaskKey] = r.At
		}
	}
	return s
}

// before reports whether the review started after a run on a task it judges. An
// earlier one judged the work of somebody else.
func (s started) before(review *runnermodel.Run) bool {
	if !review.ReviewsEpic() {
		at, ok := s.byID[review.TaskID]
		return ok && !review.CreatedAt.Before(at)
	}
	return slices.ContainsFunc(review.ReviewTasks, func(key string) bool {
		at, ok := s.byKey[key]
		return ok && !review.CreatedAt.Before(at)
	})
}
