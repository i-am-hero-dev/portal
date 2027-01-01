package service

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/utc"
)

var (
	_ agentevent.TranscriptWriter = (*TranscriptService)(nil)
	_ agentevent.TranscriptReader = (*TranscriptService)(nil)
)

// TranscriptConfig holds the dependencies of TranscriptService.
type TranscriptConfig struct {
	Transcripts agentevent.TranscriptStorage
	Intervals   agentevent.IntervalStorage
	// Tasks resolves task keys with tenant and area scope; it decides which
	// sessions a caller may read (see Turns).
	Tasks agentevent.TaskResolver
	// Uploads and Jobs together move the cleaning of an upload out of the
	// request (Accept stores the body and starts a job). Both nil: Accept
	// cleans in the request, which is how a hub without Temporal works.
	Uploads agentevent.UploadStorage
	Jobs    agentevent.TranscriptJobs
	Logger  *zap.Logger
	// Clock is the time source; nil means utc.Now.
	Clock func() time.Time
}

// Validate checks that every dependency is set.
func (c *TranscriptConfig) Validate() error {
	switch {
	case c.Transcripts == nil:
		return errors.New("agentevent transcripts: storage is required")
	case c.Intervals == nil:
		return errors.New("agentevent transcripts: interval storage is required")
	case c.Tasks == nil:
		return errors.New("agentevent transcripts: task resolver is required")
	case c.Logger == nil:
		return errors.New("agentevent transcripts: logger is required")
	case (c.Uploads == nil) != (c.Jobs == nil):
		return errors.New("agentevent transcripts: uploads and jobs are set together")
	}
	return nil
}

// TranscriptService stores and reads session transcripts.
type TranscriptService struct {
	cfg   TranscriptConfig
	nowFn func() time.Time
}

// NewTranscriptService validates cfg and creates the service.
func NewTranscriptService(cfg TranscriptConfig) (*TranscriptService, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	now := cfg.Clock
	if now == nil {
		now = utc.Now
	}
	return &TranscriptService{cfg: cfg, nowFn: now}, nil
}

// Save validates, redacts and stores one transcript in the calling goroutine,
// replacing the earlier upload of the same session (the hook re-sends the
// growing file on every Stop, so the call is idempotent). The upload API goes
// through Accept; the background job and the hub without Temporal come here.
func (s *TranscriptService) Save(ctx context.Context, in *model.TranscriptInput, machine string) (*agentevent.TranscriptResult, error) {
	return s.cleaner().Clean(ctx, in, machine)
}

func (s *TranscriptService) cleaner() *Cleaner {
	return &Cleaner{transcripts: s.cfg.Transcripts, intervals: s.cfg.Intervals, uploads: s.cfg.Uploads, log: s.cfg.Logger, nowFn: s.nowFn}
}
