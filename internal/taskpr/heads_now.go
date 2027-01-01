package taskpr

import (
	"context"

	taskmodel "iamhero.dev/internal/task/model"
)

// HeadsNow reads the ends of the task's open pull requests from GitHub: the stored ones wait
// for a webhook. It is for a hand-over, never for a page.
func (s *Service) HeadsNow(ctx context.Context, t *taskmodel.Task) (heads taskmodel.PullHeads, err error) {
	repos, err := s.Repos(ctx, t.ProjectID)
	if err != nil {
		return heads, err
	}
	known, err := s.recorded(ctx, t)
	if err != nil {
		return heads, err
	}
	github, cancel := context.WithTimeout(ctx, readTime)
	defer cancel()
	found := s.pullsOf(github, t, known, repos)
	for i := range found.live {
		if found.live[i].Open {
			heads.Last = append(heads.Last, found.live[i].HeadSHA)
		}
	}
	return heads, found.unread
}
