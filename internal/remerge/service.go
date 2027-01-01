package remerge

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Queue is what Service needs of the Store.
type Queue interface {
	Take(ctx context.Context, rn *model.Runner, now time.Time) (*Job, error)
	Report(ctx context.Context, rn *model.Runner, id bson.ObjectID, r *proto.ResolutionReport) error
}

var _ Queue = (*Store)(nil)

// Service gives the jobs to machines.
type Service struct {
	Jobs Queue
	// Every is how often a request that waits for a job looks again.
	Every time.Duration
	// Stopping ends the waiting requests when the hub stops; nil = never.
	Stopping <-chan struct{}
}

// Lease waits up to wait for a job of the machine's owner.
func (s *Service) Lease(ctx context.Context, rn *model.Runner, wait time.Duration) (*Job, error) {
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
		j, err := s.Jobs.Take(ctx, rn, utc.Now())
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

// Report stores what rn found.
func (s *Service) Report(ctx context.Context, rn *model.Runner, id string, r *proto.ResolutionReport) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return errx.Validation("bad id of a resolution job")
	}
	switch r.Outcome {
	case proto.ResolutionPatch:
		if r.Patch == "" || len(r.Patch) > proto.MaxResolution {
			return errx.Validation("a patch is 1 byte to 16 KB")
		}
	case proto.ResolutionNone, proto.ResolutionTooLong, proto.ResolutionUnavailable:
		if r.Patch != "" {
			return errx.Validation("only the outcome patch has a patch")
		}
	default:
		return errx.Validation("unknown outcome of a resolution job")
	}
	return s.Jobs.Report(ctx, rn, oid, r)
}
