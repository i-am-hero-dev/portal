package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// outOfCheckout moves a start in the owner's own checkout of a repo to a copy
// made for the task: several sessions and the owner share that checkout, and
// task work there would mix with theirs. A project without repos has no copy to
// work in, so its session keeps the folder.
func (s *ScheduledStart) outOfCheckout(ctx context.Context, t *taskmodel.Task, rn *model.Runner, r *model.Run) error {
	shared := rn.Status.SharedCheckout(r.Start.Folder)
	if shared == "" {
		return nil
	}
	repos, err := s.Repos(ctx, t.ProjectID)
	if err != nil {
		return fmt.Errorf("list the project's repos: %w", err)
	}
	if len(repos) == 0 {
		return nil
	}
	i := slices.IndexFunc(repos, func(repo string) bool { return strings.EqualFold(repo, shared) })
	if i < 0 {
		return errx.Conflict("the session's folder is the shared checkout of " + shared + ", which is not a repo of this task's project: add the repo to the project, or schedule the message for a session in another folder")
	}
	r.Repos, r.Start.Folder = []string{repos[i]}, ""
	return nil
}
