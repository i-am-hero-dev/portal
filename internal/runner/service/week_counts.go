package service

import (
	"context"
	"time"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// WeekCountStore stores the weekly counts of runner-hosted sessions.
type WeekCountStore interface {
	Recount(ctx context.Context, since time.Time) error
	WeeksSince(ctx context.Context, since time.Time) ([]model.WeekCount, error)
}

// WeekCounts counts runner-hosted sessions by week in the background and
// gives the Sessions page the stored result.
type WeekCounts struct {
	store WeekCountStore
	now   func() time.Time
}

// NewWeekCounts creates the service.
func NewWeekCounts(store WeekCountStore) *WeekCounts {
	return &WeekCounts{store: store, now: utc.Now}
}

// Recount counts the shown weeks of every tenant again.
func (s *WeekCounts) Recount(ctx context.Context) error {
	return s.store.Recount(ctx, model.FirstCountedWeek(s.now()))
}

// Weeks returns the shown weeks of the session's tenant, newest first; nil
// when it had no runner-hosted session in them.
func (s *WeekCounts) Weeks(ctx context.Context) ([]model.WeekCount, error) {
	now := s.now()
	stored, err := s.store.WeeksSince(ctx, model.FirstCountedWeek(now))
	if err != nil {
		return nil, err
	}
	return model.FillWeeks(stored, now), nil
}
