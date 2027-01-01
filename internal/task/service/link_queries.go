// Package service — link_queries.go implements task.LinkQueries: finding the
// tasks that share a link. It only validates input; scoping (tenant, area
// token) is the storage filter's job.
package service

import (
	"context"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// LinkQueryService lists tasks by shared link.
type LinkQueryService struct{ storage task.LinkStorage }

var _ task.LinkQueries = (*LinkQueryService)(nil)

// NewLinkQueryService creates the service on a link storage.
func NewLinkQueryService(s task.LinkStorage) *LinkQueryService { return &LinkQueryService{storage: s} }

// ListByLink validates the key and returns the tasks that share it.
func (s *LinkQueryService) ListByLink(ctx context.Context, key string) ([]*model.Task, error) {
	if err := model.ValidateLinkKey(key); err != nil {
		return nil, err
	}
	return s.storage.FindByLinkKey(ctx, key, task.MaxTasksByLink)
}

// ListByFiledPoints is the search of task.LinkQueries.
func (s *LinkQueryService) ListByFiledPoints(ctx context.Context, keys []string) ([]*model.Task, error) {
	return s.storage.FindByFiledPoints(ctx, keys)
}

// CountByLinks returns the number of tasks per key; invalid keys are skipped
// (they cannot match anything) so one bad value does not hide the others.
func (s *LinkQueryService) CountByLinks(ctx context.Context, keys []string) (map[string]int, error) {
	valid := make([]string, 0, len(keys))
	for _, k := range keys {
		if model.ValidateLinkKey(k) == nil {
			valid = append(valid, k)
		}
	}
	if len(valid) == 0 {
		return map[string]int{}, nil
	}
	return s.storage.CountByLinkKeys(ctx, valid)
}
