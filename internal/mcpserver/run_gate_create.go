package mcpserver

import (
	"context"
	"strings"

	"iamhero.dev/internal/apitoken/model"
)

// checkRunCreate is the run gate of create_task (HERO-286 review): a run
// creates a subtask of its own task tree, or a task in a project its scope
// makes writable; the parent must be in the same project and the
// dependencies must be tasks the run may read.
func checkRunCreate(ctx context.Context, tok *model.Token, project string, args map[string]any, parentOf TaskParent) error {
	parent, _ := args["parent_key"].(string)
	if parent != "" {
		if parentOf == nil {
			return errRunScope("create a task under " + parent)
		}
		_, pp, err := parentOf(ctx, parent)
		if err != nil || !strings.EqualFold(pp, project) {
			return errRunScope("create a task under " + parent + " in project " + project)
		}
	}
	ownSubtask := parent != "" && checkRunTask(ctx, tok, parent, parentOf) == nil
	if !ownSubtask {
		if err := checkRunProject(ctx, tok, project, true, parentOf); err != nil {
			return err
		}
	}
	deps, _ := args["depends_on"].([]any)
	for _, d := range deps {
		key, _ := d.(string)
		if checkRunTask(ctx, tok, key, parentOf) == nil {
			continue
		}
		if parentOf == nil {
			return errRunScope("depend on " + key)
		}
		if _, dp, err := parentOf(ctx, key); err != nil || !runProjectAllowed(ctx, tok, dp, false, parentOf) {
			return errRunScope("depend on " + key)
		}
	}
	return nil
}
