package service

import (
	"context"
	"errors"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
)

// TestJobs knows which test job a machine runs now.
type TestJobs interface {
	// Working returns a task of the job; an error when rn does not run it for repo.
	Working(ctx context.Context, rn *model.Runner, id bson.ObjectID, repo string) (bson.ObjectID, error)
}

// SetTestJobs lets a machine read the repo of its test job. It never gets a token
// that can write.
func (s *Runs) SetTestJobs(t TestJobs) { s.tests = t }

// SetResolutions does the same for the job of a merge patch, see package remerge.
func (s *Runs) SetResolutions(t TestJobs) { s.resolutions = t }

// tokenTask is the task whose run, or test job, of rn may get a token for repo.
func (s *Runs) tokenTask(ctx context.Context, rn *model.Runner, id, repo string, write bool) (bson.ObjectID, error) {
	r, err := s.ownRun(ctx, rn, id, repo)
	if err == nil {
		return r.TaskID, nil
	}
	oid, bad := bson.ObjectIDFromHex(id)
	if write || bad != nil || !errors.Is(err, runner.ErrRunNotFound) {
		return bson.NilObjectID, err
	}
	for _, jobs := range []TestJobs{s.tests, s.resolutions} {
		if jobs == nil {
			continue
		}
		var task bson.ObjectID
		if task, err = jobs.Working(ctx, rn, oid, strings.ToLower(repo)); err == nil {
			return task, nil
		}
	}
	return bson.NilObjectID, err
}
