package mcpserver

import (
	"context"
	"strings"

	"iamhero.dev/internal/apitoken/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// checkRunCreate is the run gate of create_task (HERO-286 review): a run
// creates a subtask of its own task tree, or a task in a project its scope
// makes writable; the parent must be in the same project and the
// dependencies, and the task a checks link points at, must be tasks the run
// may read.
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
	for _, key := range namedTasks(args) {
		if !runMayRead(ctx, tok, key, parentOf) {
			return errRunScope("depend on or check " + key)
		}
	}
	return nil
}

// namedTasks are the tasks that the input of create_task points at besides the
// parent: its dependencies and its checks links. An entry that is not a key
// stays in as "", so it is refused.
func namedTasks(args map[string]any) []string {
	var keys []string
	deps, _ := args["depends_on"].([]any)
	for _, d := range deps {
		key, _ := d.(string)
		keys = append(keys, key)
	}
	links, _ := args["links"].([]any)
	for _, l := range links {
		link, _ := l.(map[string]any)
		kind, _ := link["kind"].(string)
		key, _ := link["url"].(string)
		if strings.EqualFold(strings.TrimSpace(kind), taskmodel.LinkChecks) {
			keys = append(keys, key)
		}
	}
	return keys
}

// runMayRead: the task is in the run's own tree or in a project it reads.
func runMayRead(ctx context.Context, tok *model.Token, key string, parentOf TaskParent) bool {
	if checkRunTask(ctx, tok, key, parentOf) == nil {
		return true
	}
	if parentOf == nil {
		return false
	}
	_, project, err := parentOf(ctx, key)
	return err == nil && runProjectAllowed(ctx, tok, project, false, parentOf)
}
