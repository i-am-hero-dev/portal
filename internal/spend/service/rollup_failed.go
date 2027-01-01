package service

import (
	"context"
	"slices"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/spend/model"
	"iamhero.dev/pkg/logctx"
)

const (
	// maxFailed bounds the stored list of failed sources.
	maxFailed = 500
	// longestWait is the time between two tries of a source that keeps failing.
	longestWait = time.Hour
)

// failedBefore finds the failed sources whose time has come and that a list
// from since does not hold. One that is no longer stored leaves the mark; gone
// says that this happened. One that was written again has another time and is
// in the list from since.
func (r *Rollup) failedBefore(ctx context.Context, list lister, mark *model.Mark, since time.Time, beat func()) (again []source, gone bool) {
	mark.Failed = slices.DeleteFunc(slices.Clone(mark.Failed), func(f model.FailedSource) bool {
		if !f.At.Before(since) || r.now().Before(f.Next) {
			return false
		}
		beat()
		same, err := list(ctx, f.At, f.At)
		if err != nil {
			logctx.L(ctx, r.log).Warn("find a failed spend source", zap.String("source", f.Name), zap.Error(err))
			return false
		}
		for _, s := range same {
			if s.tenant == f.Tenant && s.name == f.Name {
				again = append(again, s)
				return false
			}
		}
		gone = true
		return true
	})
	return again, gone
}

// waits says that this very write of the source failed and its next try is
// still to come. One that was written since is taken at once.
func (r *Rollup) waits(mark *model.Mark, s source) bool {
	return slices.ContainsFunc(mark.Failed, func(f model.FailedSource) bool {
		return f.Tenant == s.tenant && f.Name == s.name && f.At.Equal(s.at) && r.now().Before(f.Next)
	})
}

// note keeps the list of failed sources: a success takes the source off, a
// failure puts it on with a longer wait each time. A source is never given up,
// or its spend would be missing with nobody told. It returns false when the
// list has no room: the pass must stop before this source.
func (r *Rollup) note(ctx context.Context, mark *model.Mark, kind string, s source, failed error) bool {
	i := slices.IndexFunc(mark.Failed, func(f model.FailedSource) bool { return f.Tenant == s.tenant && f.Name == s.name })
	if failed == nil {
		if i >= 0 {
			mark.Failed = slices.Delete(slices.Clone(mark.Failed), i, i+1)
		}
		return true
	}
	entry := model.FailedSource{Tenant: s.tenant, Name: s.name, At: s.at, Tries: 1}
	if i >= 0 {
		entry.Tries = mark.Failed[i].Tries + 1
	}
	wait := min(time.Duration(entry.Tries)*time.Minute, longestWait)
	entry.Next = r.now().Add(wait)
	logctx.L(ctx, r.log).Error("spend by hour: a source failed", zap.String("kind", kind), zap.String("source", s.name),
		zap.String("tenant_id", s.tenant), zap.Int("tries", entry.Tries), zap.Duration("next_in", wait), zap.Error(failed))
	switch {
	case i >= 0:
		mark.Failed = slices.Clone(mark.Failed)
		mark.Failed[i] = entry
	case len(mark.Failed) >= maxFailed:
		return false
	default:
		mark.Failed = append(slices.Clone(mark.Failed), entry)
	}
	return true
}
