package testtrain

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Service gives the jobs to machines.
type Service struct {
	Store *Store
	// On is the switch of the train: without it no machine gets a job. One that runs may
	// still end.
	On bool
	// Every is how often a request that waits for a job looks again.
	Every time.Duration
	// Stopping ends the waiting requests when the hub stops; nil = never.
	Stopping <-chan struct{}
	// Ended tells the trains that a job of theirs ended; nil = nobody is told.
	Ended func(ctx context.Context, j *Job) error
	Log   *zap.Logger
}

// Queue adds a job for the caller's tenant, or its tasks to the one that is there.
func (s *Service) Queue(ctx context.Context, j *Job) (*Job, error) {
	if err := j.validate(); err != nil {
		return nil, err
	}
	in := *j
	in.TenantID, in.CreatedAt = tenant.MustGet(ctx), utc.Now()
	return s.Store.Add(ctx, &in)
}

// Lease waits up to wait for a job that rn may do now. A machine whose owner did not
// turn test jobs on gets none: the command runs there outside the agent's sandbox.
func (s *Service) Lease(ctx context.Context, rn *model.Runner, wait time.Duration) (*Job, error) {
	if !rn.Status.TestJobs {
		return nil, ErrNoJob
	}
	over := time.NewTimer(wait)
	defer over.Stop()
	again := time.NewTicker(s.Every)
	defer again.Stop()
	for {
		select {
		case <-s.Stopping:
			return nil, ErrNoJob
		default:
		}
		j, err := s.take(ctx, rn)
		if !errors.Is(err, ErrNoJob) {
			return j, err
		}
		select {
		case <-ctx.Done():
			return nil, ErrNoJob
		case <-s.Stopping:
			return nil, ErrNoJob
		case <-over.C:
			return nil, ErrNoJob
		case <-again.C:
		}
	}
}

func (s *Service) take(ctx context.Context, rn *model.Runner) (*Job, error) {
	if !s.On {
		return nil, ErrNoJob
	}
	return s.Store.Take(ctx, rn, utc.Now())
}

// Report stores what rn says about its job.
func (s *Service) Report(ctx context.Context, rn *model.Runner, id string, r *Report) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return errx.Validation("bad id of a test job")
	}
	if err = r.validate(); err != nil {
		return err
	}
	in := *r
	in.Log, in.Reason = end(r.Log, proto.MaxTestLog), end(r.Reason, maxReason)
	if err = s.Store.Report(ctx, rn, oid, &in, utc.Now()); err != nil {
		return err
	}
	if s.Ended == nil || in.State == Running || in.State == Waiting {
		return nil
	}
	// The result is stored, so the machine is done: a train that is not told looks by
	// itself within a minute.
	j, err := s.Store.Get(ctx, rn.TenantID, oid)
	if err == nil {
		err = s.Ended(ctx, j)
	}
	if err != nil {
		logctx.L(ctx, s.Log).Warn("tell the test trains that a job ended", zap.String("job", id), zap.Error(err))
	}
	return nil
}
