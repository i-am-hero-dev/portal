package mcpserver

import (
	"context"
	"strings"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// orchestratorTools is everything a run that orchestrates a project may call,
// with the input field that must name the project or a task of it. A tool that
// is not here is refused: it writes no code and reviews nothing (claim_task,
// report_progress, review_task), changes no settings, and starts no deploy.
var orchestratorTools = map[string]string{
	toolGuide:           "",
	"get_project":       fieldProjectKey,
	"list_tasks":        fieldProjectKey,
	"search_tasks":      fieldProjectKey,
	"get_task":          fieldTaskKey,
	"list_verdicts":     fieldProjectKey,
	"review_history":    fieldTaskKey,
	"list_sessions":     fieldProjectKey,
	"work_in_flight":    fieldProjectKey,
	"assign_task":       fieldTaskKey,
	"unassign_task":     fieldTaskKey,
	"start_run":         fieldTaskKey, // only which task: checkRoleStart
	"start_review":      fieldTaskKey,
	"end_review":        fieldTaskKey,
	"create_task":       fieldProjectKey,
	"comment_task":      fieldTaskKey,
	"ask_owner":         fieldTaskKey,
	"wal_read":          fieldProjectKey,
	"wal_append":        fieldProjectKey,
	"release_candidate": fieldProjectKey,
	"release_status":    fieldProjectKey,
	"list_open_prs":     fieldProjectKey,
	"hold_commit":       fieldProjectKey,
	"clear_mark":        fieldProjectKey,
	"approve_commit":    fieldProjectKey,
	// The task, or without one project_key (checkRoleAbout), says which project the
	// message is about; the tool itself then refuses a session that does not work there.
	"send_session_message": fieldTaskKey,
	// Only to close a task, and only by the closing rule (checkRoleClose).
	"update_task": fieldTaskKey,
}

// roleGate is runGate for a run with a role. A role this server does not know
// may do nothing.
func roleGate(ctx context.Context, tok *model.Token, tool string, in any, parentOf TaskParent) error {
	if tok.IsReviewer() {
		return reviewerGate(ctx, tok, tool, in, parentOf)
	}
	field, ok := orchestratorTools[tool]
	if !tok.IsOrchestrator() || !ok {
		return errRunScope("call " + tool)
	}
	if field == "" {
		return nil
	}
	args, err := toolArgs(in)
	if err != nil {
		return errRunScope("call " + tool)
	}
	val, _ := args[field].(string)
	if field == fieldProjectKey {
		if val == "" || !strings.EqualFold(val, tok.ProjectKey) {
			return errRunScope("call " + tool + " without project_key " + tok.ProjectKey)
		}
	} else if val == "" {
		if err := checkRoleAbout(tok, tool, args); err != nil {
			return err
		}
	} else if err := checkRoleTask(ctx, tok, val, parentOf); err != nil {
		return err
	}
	switch tool {
	case "create_task":
		return checkRoleCreate(ctx, tok, args, parentOf)
	case "ask_owner":
		return checkRoleQuestions(args)
	case "send_session_message":
		// A search that fits several sessions answers with their names, those of
		// other projects too.
		if _, sent := args["to"]; sent {
			return errRunScope("look for a session with to: give the session_id from list_sessions")
		}
	case "update_task":
		return checkRoleUpdate(args)
	case "start_run":
		return checkRoleStart(args)
	case "wal_append":
		return checkRoleTasks(ctx, tok, args["task_keys"], parentOf)
	}
	return nil
}

// checkRoleAbout is a call without its task_key. Only a message may be about no
// task; it then names the project. The refusal says which field is missing.
func checkRoleAbout(tok *model.Token, tool string, args map[string]any) error {
	missing := "call " + tool + " without task_key: pass task_key of a task of project " + tok.ProjectKey
	if tool != "send_session_message" {
		return errRunScope(missing)
	}
	if key, _ := args[fieldProjectKey].(string); key != "" && strings.EqualFold(key, tok.ProjectKey) {
		return nil
	}
	return errRunScope(missing + ", or, for a message about no task, project_key " + tok.ProjectKey)
}

// checkRoleTask allows the tasks of the run's project.
func checkRoleTask(ctx context.Context, tok *model.Token, key string, parentOf TaskParent) error {
	if key != "" && parentOf != nil {
		if _, project, err := parentOf(ctx, key); err == nil && project != "" && strings.EqualFold(project, tok.ProjectKey) {
			return nil
		}
	}
	return errRunScope("touch task " + key + " (only tasks of project " + tok.ProjectKey + ")")
}

// checkRoleTasks is checkRoleTask for a list of keys.
func checkRoleTasks(ctx context.Context, tok *model.Token, keys any, parentOf TaskParent) error {
	list, _ := keys.([]any)
	for _, k := range list {
		key, _ := k.(string)
		if err := checkRoleTask(ctx, tok, key, parentOf); err != nil {
			return err
		}
	}
	return nil
}

// checkRoleStart: the project decides how and where the run works.
func checkRoleStart(args map[string]any) error {
	for field, v := range args {
		if field != fieldTaskKey && v != "" {
			return errRunScope("choose the " + field + " of a run: give the task_key alone")
		}
	}
	return nil
}

// checkRoleCreate: every task the new one names is of the same project, and it
// does not quote the owner, who talks to no orchestrator run.
func checkRoleCreate(ctx context.Context, tok *model.Token, args map[string]any, parentOf TaskParent) error {
	if _, sent := args["owner_asked"]; sent {
		return errRunScope("create a task as asked for by the owner")
	}
	var keys []string
	if parent, _ := args["parent_key"].(string); parent != "" {
		keys = append(keys, parent)
	}
	for _, key := range append(keys, namedTasks(args)...) {
		if err := checkRoleTask(ctx, tok, key, parentOf); err != nil {
			return err
		}
	}
	return nil
}

// checkRoleQuestions: nobody talks to an orchestrator run in a chat, so it has
// no answer of the owner to write down.
// The answer stays on the task: a session named here could be of another project.
func checkRoleQuestions(args map[string]any) error {
	if _, sent := args["session_id"]; sent {
		return errRunScope("have an answer sent to a session: leave session_id out, the answer is on the task")
	}
	questions, _ := args["questions"].([]any)
	for _, q := range questions {
		question, _ := q.(map[string]any)
		positions, _ := question["positions"].([]any)
		if answer, _ := question["answer"].(string); taskmodel.CleanQuestionText(answer) != "" && len(positions) == 0 {
			return errRunScope("record an answer for the owner: ask the question and leave answer out. What two models agreed on is recorded with their positions")
		}
	}
	return nil
}

// isOrchestrator reports whether an orchestrator run is calling.
func isOrchestrator(ctx context.Context) bool {
	tok := tokenhandlers.TokenFromContext(ctx)
	return tok != nil && tok.IsOrchestrator()
}

// checkRoleUpdate allows one change of a task: its status to done.
func checkRoleUpdate(args map[string]any) error {
	for field := range args {
		if field != fieldTaskKey && field != "status" {
			return errRunScope("change " + field + " of a task")
		}
	}
	if args["status"] != taskmodel.StatusDone {
		return errRunScope("set a status other than " + taskmodel.StatusDone)
	}
	return nil
}

// checkRoleClose applies the closing rule to an orchestrator run, whose only
// change of a task is to close it. Without the facts nothing is closed.
func (s *Server) checkRoleClose(ctx context.Context, t *taskmodel.Task) error {
	if !isOrchestrator(ctx) {
		return nil
	}
	if s.releases == nil {
		return errRunScope("close a task: this server cannot check the closing rule")
	}
	return s.releases.MayClose(ctx, t)
}
