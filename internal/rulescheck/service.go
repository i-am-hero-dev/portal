package rulescheck

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Service queues the checks and gives them to machines.
type Service struct {
	Jobs Queue
	// Every is how often a request that waits for a job looks again.
	Every time.Duration
	// Stopping ends the waiting requests when the hub stops; nil = never.
	Stopping <-chan struct{}
}

// Queue adds the check of a head and base for the caller's tenant. The one that is there
// stays as it is, with its result.
func (s *Service) Queue(ctx context.Context, j *Job) (*Job, error) {
	in := *j
	in.Repo, in.TenantID, in.CreatedAt = strings.ToLower(in.Repo), tenant.MustGet(ctx), utc.Now()
	if err := in.validate(); err != nil {
		return nil, err
	}
	return s.Jobs.Add(ctx, &in)
}

// Lease waits up to wait for a job that rn may do: one of a repo it has a checkout of. A
// machine whose owner did not turn test jobs on gets none. current reads the machine again
// before each later look and after a claim: its access may be gone by then.
func (s *Service) Lease(ctx context.Context, rn *model.Runner, wait time.Duration, current Current) (*Job, error) {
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
		repos := held(rn)
		if !rn.Status.TestJobs || len(repos) == 0 {
			return nil, ErrNoJob
		}
		j, err := s.Jobs.Take(ctx, rn, repos, utc.Now())
		if err == nil {
			return s.confirm(ctx, j, current)
		}
		if !errors.Is(err, ErrNoJob) {
			return nil, err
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
		if rn, err = current(ctx); err != nil {
			return nil, err
		}
	}
}

// confirm reads the machine twice after the claim. A read takes the token before the
// membership and a token is never unrevoked: live on the second read, it was live with the first.
func (s *Service) confirm(ctx context.Context, j *Job, current Current) (*Job, error) {
	var err error
	for range 2 {
		var rn *model.Runner
		if rn, err = current(ctx); err != nil || !rn.Status.TestJobs || !slices.Contains(held(rn), j.Repo) {
			if back := s.Jobs.Untake(context.WithoutCancel(ctx), j); back != nil {
				return nil, errors.Join(err, back)
			}
			if err != nil {
				return nil, err
			}
			return nil, ErrNoJob
		}
	}
	return j, nil
}

// Current reads the machine of a waiting request as it is now, or says why it has no access.
type Current func(context.Context) (*model.Runner, error)

// Expire counts a failed try for every silent job, also when no machine asks or reports.
func (s *Service) Expire(ctx context.Context) error { return s.Jobs.Expire(ctx, utc.Now()) }

// held lists the repos that rn has a checkout of, in lower case.
func held(rn *model.Runner) []string {
	var out []string
	for _, c := range rn.Status.Checkouts {
		out = append(out, strings.ToLower(c.Repo))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Report stores what rn says about its job.
func (s *Service) Report(ctx context.Context, rn *model.Runner, id string, r *proto.RulesReport) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return errx.Validation("bad id of a code-rules check")
	}
	in, err := checked(r)
	if err != nil {
		return err
	}
	return s.Jobs.Report(ctx, rn, oid, in, utc.Now())
}
