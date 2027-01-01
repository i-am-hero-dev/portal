//go:build integration

package storage_test

import (
	"context"
	"errors"
	"sync"

	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
)

// timers stands in for Temporal: one timer per reminder, kept until its time.
type timers struct {
	pending map[string]*model.Reminder
	stuck   bool // Delete does nothing: the timer fires although it is not wanted
	// how many of the next calls fail
	failDelete, failUpsert int
	// how many of the next calls get no answer until the caller gives up; the
	// call itself is lost, or carried out when done is set
	hangDelete, hangUpsert int
	done                   bool
}

// hangNext reports whether the call is carried out, and its error.
func (s *timers) hangNext(ctx context.Context, left *int) (bool, error) {
	if *left == 0 {
		return true, nil
	}
	*left--
	<-ctx.Done()
	return s.done, ctx.Err()
}

func failNext(left *int) error {
	if *left == 0 {
		return nil
	}
	*left--
	return errors.New("temporal is away")
}

func (s *timers) Upsert(ctx context.Context, r *model.Reminder) error {
	if err := failNext(&s.failUpsert); err != nil {
		return err
	}
	do, err := s.hangNext(ctx, &s.hangUpsert)
	if _, ok := s.pending[r.ID.Hex()]; do && !ok && r.Enabled {
		s.pending[r.ID.Hex()] = r
	}
	return err
}

func (s *timers) Delete(ctx context.Context, id string) error {
	if err := failNext(&s.failDelete); err != nil {
		return err
	}
	do, err := s.hangNext(ctx, &s.hangDelete)
	if do && !s.stuck {
		delete(s.pending, id)
	}
	return err
}

// locked lets several goroutines plan at once.
type locked struct {
	mu   sync.Mutex
	next reminder.Scheduler
}

func (l *locked) Upsert(ctx context.Context, r *model.Reminder) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.next.Upsert(ctx, r)
}

func (l *locked) Delete(ctx context.Context, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.next.Delete(ctx, id)
}
