package service

import (
	"bytes"
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// OnListChange sets what runs after the runners of a tenant, or what the
// settings page shows of them, changed.
func (s *Service) OnListChange(f func(tenantID string)) { s.changed = f }

// OnBack sets what runs after a runner said hello that was offline.
func (s *Service) OnBack(f func(ctx context.Context, tenantID string)) { s.back = f }

func (s *Service) noteChange(tenantID string) {
	if s.changed != nil {
		s.changed(tenantID)
	}
}

// showsNew says whether a hello changes what the page shows: r is the runner as
// it was before. A runner says hello every 30 seconds and mostly repeats itself.
// The free disk moves all the time and is left to the page's own recheck.
func showsNew(r *model.Runner, st *model.Status, now time.Time) bool {
	if !r.Online(now) {
		return true
	}
	was, is := r.Status, *st
	was.FreeGB, is.FreeGB = 0, 0
	// As stored: the database keeps times to the millisecond.
	a, errA := bson.Marshal(was)
	b, errB := bson.Marshal(is)
	return errA != nil || errB != nil || !bytes.Equal(a, b)
}
