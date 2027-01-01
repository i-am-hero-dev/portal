package followup

import (
	"context"
	"errors"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

type Lookup func(context.Context, []string) ([]*model.Task, error)

func NeedsLookup(r *model.Review) bool {
	for _, p := range r.FollowUps {
		if p.CoveredBy != "" && p.Destination == "" {
			return true
		}
	}
	return false
}

// Resolve only trusts keys from a scoped read. A hosted verdict survives a bad reference.
func Resolve(ctx context.Context, source *model.Task, r *model.Review, find Lookup, hosted bool, log *zap.Logger) error {
	if !NeedsLookup(r) {
		return nil
	}
	if find == nil {
		return errors.New("coverage lookup unavailable")
	}
	var keys []string
	for _, p := range r.FollowUps {
		if p.CoveredBy != "" && p.Destination == "" {
			keys = append(keys, strings.ToUpper(strings.TrimSpace(p.CoveredBy)))
		}
	}
	tasks, err := find(ctx, keys)
	if err != nil {
		return err
	}
	cache := map[string]*model.Task{}
	for _, t := range tasks {
		cache[t.Key] = t
	}
	points := append([]model.ReviewPoint(nil), r.FollowUps...)
	for i := range points {
		p := &points[i]
		if p.CoveredBy == "" || p.Destination != "" {
			continue
		}
		key := strings.ToUpper(strings.TrimSpace(p.CoveredBy))
		t := cache[key]
		if t == nil || t.Key != key || t.ID == source.ID || t.TenantID != source.TenantID || t.ProjectID != source.ProjectID {
			if !hosted {
				return errx.Validation("covered_by must name another task in this project")
			}
			if log != nil {
				logctx.L(ctx, log).Warn("dropped invalid covered_by", zap.Int("finding", i))
			}
			p.CoveredBy = ""
			continue
		}
		p.CoveredBy = ""
		if p.Severity == model.SeverityNit {
			continue
		}
		if model.IsClosed(t.Status) && !(t.Status == model.StatusDone && !r.StartedAt.IsZero() && t.ClosedSince().After(r.StartedAt)) {
			p.AgainAfter = key
			continue
		}
		p.CoveredBy = key
		p.Destination = key
	}
	r.FollowUps = points
	return nil
}

type startKey struct{}
type protectedKeys struct{}

// Protect keeps a covering task read-only even if it is also this source's collector.
func Protect(ctx context.Context, r *model.Review) context.Context {
	keys := map[string]bool{}
	for _, p := range r.FollowUps {
		if p.CoveredBy != "" {
			keys[p.CoveredBy] = true
		}
	}
	ctx = context.WithValue(ctx, startKey{}, r.StartedAt)
	return context.WithValue(ctx, protectedKeys{}, keys)
}

func protected(ctx context.Context, key string) bool {
	keys, _ := ctx.Value(protectedKeys{}).(map[string]bool)
	return keys[key]
}
