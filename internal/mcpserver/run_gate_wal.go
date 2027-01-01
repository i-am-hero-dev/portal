package mcpserver

import (
	"context"
	"strings"

	"iamhero.dev/internal/apitoken/model"
)

// checkRunOwnProject allows only the project of the run's task.
func checkRunOwnProject(ctx context.Context, tok *model.Token, project string, parentOf TaskParent) error {
	if project != "" && parentOf != nil {
		if _, own, err := parentOf(ctx, tok.TaskKey); err == nil && own != "" && strings.EqualFold(own, project) {
			return nil
		}
	}
	return errRunScope("use the WAL of project " + project + " (only the run's own project)")
}
