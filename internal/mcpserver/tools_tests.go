package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// Tests reads the test jobs of a task.
type Tests interface {
	OfTask(ctx context.Context, taskID bson.ObjectID) ([]testtrain.Standing, error)
	// Unplanned: the task may have a commit whose tests are not known yet.
	Unplanned(ctx context.Context, t *taskmodel.Task) (bool, error)
}

// TestView is one kind of tests of a commit of the task, in get_task.
type TestView struct {
	Kind   string     `json:"kind"`
	Repo   string     `json:"repo"`
	SHA    string     `json:"sha"`
	State  string     `json:"state" jsonschema:"waiting, running, passed, failed or broken (nobody could run it)"`
	Reason string     `json:"reason,omitempty"`
	Since  *time.Time `json:"since,omitempty" jsonschema:"when it was queued, or taken by a machine"`
	Ended  *time.Time `json:"ended,omitempty"`
	Output string     `json:"output,omitempty" jsonschema:"address of the end of the output, for a person"`
}

// taskTests lists them. testing: one still waits or runs. A read error leaves them out
// (the task itself still answers) and is logged.
func (s *Server) taskTests(ctx context.Context, taskID string) (out []TestView, testing bool) {
	id, err := bson.ObjectIDFromHex(taskID)
	if s.cfg.Tests == nil || err != nil {
		return nil, false
	}
	all, err := s.cfg.Tests.OfTask(ctx, id)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("tests of the task", zap.String("task", taskID), zap.Error(err))
		return nil, false
	}
	for i := range all {
		one := &all[i]
		testing = testing || one.Open()
		v := TestView{Kind: one.Kind, Repo: one.Repo, SHA: one.SHA, State: one.State()}
		if j := one.Job; j != nil {
			v.Reason, v.Since, v.Ended = j.Reason, &j.CreatedAt, j.EndedAt
			if j.StartedAt != nil {
				v.Since = j.StartedAt
			}
			if j.EndedAt != nil {
				v.Output = strings.TrimRight(s.cfg.BaseURL, "/") + "/test-jobs/" + j.ID.Hex()
			}
		}
		out = append(out, v)
	}
	return out, testing
}

// checkTested refuses the review of a commit whose tests did not pass: it starts by itself
// when they do, and a failure sends the task back. What nobody could run holds nothing.
func (s *Server) checkTested(ctx context.Context, t *taskmodel.Task, sha string) error {
	if s.cfg.Tests == nil {
		return nil
	}
	soon, err := s.cfg.Tests.Unplanned(ctx, t)
	if err != nil {
		return fmt.Errorf("read the tests of %s: %w", t.Key, err)
	}
	if soon {
		return errx.Conflict("the tests of this commit are not over yet: which ones the task needs is being read after a hand-over or a push, usually for a few seconds. The review comes after them. When it takes longer the newest comments of the task say why; iamhero tries again by itself")
	}
	all, err := s.cfg.Tests.OfTask(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("read the tests of %s: %w", t.Key, err)
	}
	if open := testtrain.OpenKinds(all, sha); open != "" {
		return errx.Conflict("the tests of this commit are not over yet (" + open + "): the review comes after them. When they fail the task goes back to its author by itself")
	}
	if red := testtrain.FailedKinds(all, sha); red != "" {
		return errx.Conflict("tests of this commit failed (" + red + "), so there is nothing to review: the task goes back to its author by itself. To run them once more hand the same commit over again")
	}
	return nil
}
