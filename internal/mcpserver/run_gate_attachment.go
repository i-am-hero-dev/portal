package mcpserver

import (
	"context"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/attachment"
)

// runCanSeeAttachment narrows a run token to the files of its own task (and
// subtasks) or of its task's project; the tenant and area check of
// canSeeAttachment alone would let it read any task's files.
func (s *Server) runCanSeeAttachment(ctx context.Context, a *attachment.Attachment) error {
	tok := tokenhandlers.TokenFromContext(ctx)
	if tok == nil || !tok.IsRun() {
		return nil
	}
	taskKey := ""
	if !a.TaskID.IsZero() {
		t, err := s.cfg.Tasks.GetByID(ctx, a.TaskID.Hex())
		if err != nil {
			return err
		}
		taskKey = t.Key
	}
	return runAttachmentAllowed(ctx, tok, taskKey, a.ProjectID.Hex(), s.parentOf)
}

// runAttachmentAllowed: a task file of the run's task tree, or a project
// file of the run's project.
func runAttachmentAllowed(ctx context.Context, tok *model.Token, taskKey, projectID string, parentOf TaskParent) error {
	if taskKey == "" {
		if projectID == "" || projectID != tok.ProjectID {
			// Project files of a scope project are not reachable yet: the
			// attachment names its project by id, the scope by key.
			return errRunScope("read files of another project")
		}
		return nil
	}
	return checkRunTask(ctx, tok, taskKey, parentOf)
}
