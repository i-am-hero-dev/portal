package service

import (
	"context"
	"errors"
	"fmt"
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
	Tasks  agentevent.TaskResolver
	Logger *zap.Logger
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

// Save validates, redacts and stores one transcript, replacing the earlier
// upload of the same session (the hook re-sends the growing file on every
// Stop, so the call is idempotent).
//
// Retention: a transcript of a session that never worked on a task expires
// RawRetention after its last turn; once the session has any interval the
// transcript is kept. BindInterval handles a claim that comes later.
func (s *TranscriptService) Save(ctx context.Context, in *model.TranscriptInput, machine string) (*agentevent.TranscriptResult, error) {
	t, err := model.NewTranscript(in, machine, s.nowFn())
	if err != nil {
		return nil, err
	}
	ivs, err := s.cfg.Intervals.IntervalsForSession(ctx, t.SessionID)
	if err != nil {
		return nil, fmt.Errorf("load session intervals: %w", err)
	}
	linked := len(ivs) > 0
	if !linked {
		exp := t.LastAt.Add(model.RawRetention)
		t.ExpireAt = &exp
	}
	if err := s.cfg.Transcripts.UpsertTranscript(ctx, t); err != nil {
		return nil, err
	}
	s.cfg.Logger.Debug("session transcript stored", zap.String("session", t.SessionID),
		zap.Int("turns", len(t.Turns)), zap.Bool("linked", linked))
	return &agentevent.TranscriptResult{Turns: len(t.Turns), Linked: linked}, nil
}
