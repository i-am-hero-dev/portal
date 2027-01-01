package testtrain

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Of loads the jobs of a commit: every run of every kind, the first run first.
func (s *Store) Of(ctx context.Context, tenantID, repo, sha string) ([]Job, error) {
	cur, err := s.col.Find(ctx, ofCommit(tenantID, repo, sha), options.Find().SetSort(bson.D{{Key: "kind", Value: 1}, {Key: "run", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("list the test jobs of a commit: %w", err)
	}
	var out []Job
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("read the test jobs of a commit: %w", err)
	}
	return out, nil
}

// genOf is the field of a job that holds the newest plan which wants it for the task.
func genOf(taskID bson.ObjectID) string { return "gens." + taskID.Hex() }

// Leave takes the task off the waiting jobs that the plan p does not name, and drops the
// jobs that no task needs. A job that a machine has taken goes on, and so does one that a
// newer plan than p wants.
func (s *Store) Leave(ctx context.Context, p *Plan) error {
	tenantID, taskID, trains := p.TenantID, p.TaskID, p.Trains
	waiting := bson.D{{Key: "tenantID", Value: tenantID}, {Key: fieldState, Value: Waiting}}
	f := append(append(bson.D{}, waiting...), bson.E{Key: "taskIDs", Value: taskID}, bson.E{Key: genOf(taskID), Value: bson.D{{Key: "$not", Value: bson.D{{Key: "$gt", Value: p.Gen}}}}})
	var stay bson.A
	for i := range trains {
		if t := &trains[i]; !t.Stale {
			stay = append(stay, bson.D{{Key: "repo", Value: t.Repo}, {Key: "sha", Value: t.SHA}})
		}
	}
	if len(stay) > 0 {
		f = append(f, bson.E{Key: "$nor", Value: stay})
	}
	if _, err := s.col.UpdateMany(ctx, f, bson.D{{Key: "$pull", Value: bson.D{{Key: "taskIDs", Value: taskID}}}, {Key: "$unset", Value: bson.D{{Key: genOf(taskID), Value: ""}}}}); err != nil {
		return fmt.Errorf("leave the test jobs of older commits: %w", err)
	}
	if _, err := s.col.DeleteMany(ctx, append(waiting, bson.E{Key: "taskIDs", Value: bson.A{}})); err != nil {
		return fmt.Errorf("drop the test jobs of older commits: %w", err)
	}
	return nil
}

// GiveUp ends a job that still waits: nobody can run it.
func (s *Store) GiveUp(ctx context.Context, j *Job, why string, now time.Time) error {
	_, err := s.col.UpdateOne(ctx, bson.D{{Key: "_id", Value: j.ID}, {Key: "tenantID", Value: j.TenantID}, {Key: fieldState, Value: Waiting}},
		bson.D{{Key: "$set", Value: bson.D{{Key: fieldState, Value: Broken}, {Key: "reason", Value: why}, {Key: "endedAt", Value: now}}}})
	if err != nil {
		return fmt.Errorf("give up a test job: %w", err)
	}
	return nil
}

// Silent frees the jobs of the commit whose machine stopped answering, whoever's it is,
// also while no machine asks for one.
func (s *Store) Silent(ctx context.Context, tr *Train, now time.Time) error {
	return s.takeBack(ctx, ofCommit(tr.TenantID, tr.Repo, tr.SHA), now)
}

func ofCommit(tenantID, repo, sha string) bson.D {
	return bson.D{{Key: "tenantID", Value: tenantID}, {Key: "repo", Value: repo}, {Key: "sha", Value: sha}}
}
