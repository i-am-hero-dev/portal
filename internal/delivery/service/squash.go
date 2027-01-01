package service

import (
	"iamhero.dev/internal/delivery"
	"iamhero.dev/pkg/taskkey"
)

// A squash merge of a pull request to the default branch is one new commit whose subject a
// person may edit, for example to name another task ("DEMO-1 follow-up"). That commit is
// the work of the pull request's own tasks, not of the task its subject names, or that task
// would wait for an ok of a commit it never had. The push of the default branch and the
// close of the pull request come in either order, so both look.

// messageKeys returns the tasks that the message of a pushed commit ties. A commit that a
// pull request into the default branch was merged as is that pull request's work: on the
// default branch it ties the pull request's tasks, and on another branch, which only
// took it from the default one, it ties no task by its message.
func (s *Service) messageKeys(t *target, repo string, onDefault bool, pc *delivery.PushCommit) ([]string, error) {
	keys := taskkey.Find(pc.Message, t.route.ProjectKey)
	if !onDefault && len(keys) == 0 {
		return nil, nil
	}
	squash, err := delivery.SquashOf(t.ctx, s.cfg.Storage, t.route.ProjectID, repo, pc.SHA)
	switch {
	case err != nil:
		return nil, err
	case squash == nil:
		return keys, nil
	case onDefault:
		return squash, nil
	}
	return nil, nil
}

// untieSquash is delivery.UntieSquash for the project of the target; an open task page
// hears of what it changed.
func (s *Service) untieSquash(t *target, repo, sha string) error {
	return delivery.UntieSquash(t.ctx, s.cfg.Storage, t.route.ProjectID, repo, sha, s.change)
}
