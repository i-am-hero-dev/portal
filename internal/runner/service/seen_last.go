package service

import (
	"context"
	"fmt"
	"slices"

	"iamhero.dev/internal/runner/model"
)

// seenLast is the person's runner that reviews: of those whose hosted sessions of
// the pipeline can do it, the one seen last. nil = none can.
func seenLast(ctx context.Context, machines interface {
	FindActive(ctx context.Context) ([]*model.Runner, error)
}, pipeline, can string,
) (*model.Runner, error) {
	all, err := machines.FindActive(ctx)
	if err != nil {
		return nil, fmt.Errorf("list runners: %w", err)
	}
	all = slices.DeleteFunc(slices.Clone(all), func(r *model.Runner) bool {
		return !r.HasPipeline(can) || !r.HasPipeline(pipeline) || r.LastSeenAt == nil
	})
	if len(all) == 0 {
		return nil, nil //nolint:nilnil // no machine is no error
	}
	return slices.MaxFunc(all, func(a, b *model.Runner) int { return a.LastSeenAt.Compare(*b.LastSeenAt) }), nil
}
