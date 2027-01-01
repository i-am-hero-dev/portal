package mcpserver

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/errx"
)

// The run gate (HERO-165). An agent in an auto run holds a token minted for
// that run only. It may work on its own task and that task's subtasks, and
// nothing else: no other task, no inbox, projects, feedback, vaults or
// settings. Every MCP tool call passes through runGate (addTool), so a new
// tool is refused for run tokens until it is listed here.
// fieldTaskKey is the input field most tools name their task with.
const fieldTaskKey = "task_key"

// fieldProjectKey names the project in most project tools.
const fieldProjectKey = "project_key"

// HERO-286 (owner, 2026-12-04): besides its own task tree a run reads its
// own project; the task's run scope (copied onto the token as RunProjects)
// adds other projects to read, or to write in (comment, create tasks).

// runAccess is what a tool needs from the run's scope.
type runAccess int

const (
	accessNone       runAccess = iota // no task or project named (guide)
	accessOwn                         // the run's task tree only
	accessRead                        // the task tree, or a task in a readable project
	accessWrite                       // the task tree, or a task in a writable project
	accessProject                     // project_key must be readable
	accessCreate                      // project_key must be writable
	accessOwnProject                  // project_key must be the run's own project, nothing else
)

type runTool struct {
	field  string // the input field that names the task or project
	access runAccess
}

var runTools = map[string]runTool{
	"get_task":        {fieldTaskKey, accessRead},
	"comment_task":    {fieldTaskKey, accessWrite},
	"ask_owner":       {fieldTaskKey, accessOwn},
	"claim_task":      {fieldTaskKey, accessOwn},
	"release_task":    {fieldTaskKey, accessOwn},
	"report_progress": {fieldTaskKey, accessOwn},
	// review_task is deliberately absent: a work run must not review (accept)
	// its own work. A run that reviews has a role of its own (reviewerTools).
	"attachment_upload_url": {fieldTaskKey, accessOwn},
	"page_upload_url":       {fieldTaskKey, accessOwn},
	"get_page_answers":      {fieldTaskKey, accessRead},
	// Only a page of its own task tree: without task_key (a public page)
	// the gate finds no task to check and refuses.
	"delete_page": {fieldTaskKey, accessOwn},
	// The input names an attachment, not a task: the tool itself checks
	// that the attachment's task is in the run's scope (HERO-165 review).
	"attachment_download_url": {"", accessNone},
	// Same as download: the tool checks the attachment is in the run's scope.
	"delete_attachment":  {"", accessNone},
	"list_project_repos": {fieldProjectKey, accessProject},
	"list_tasks":         {fieldProjectKey, accessProject},
	"release_candidate":  {fieldProjectKey, accessProject},
	"release_status":     {fieldProjectKey, accessProject},
	"list_open_prs":      {fieldProjectKey, accessProject},
	// A run may stop a release of its own project, never let one go.
	"hold_commit":    {fieldProjectKey, accessOwnProject},
	"search_tasks":   {fieldProjectKey, accessProject},
	"get_project":    {fieldProjectKey, accessProject},
	"list_verdicts":  {fieldProjectKey, accessProject},
	"review_history": {fieldTaskKey, accessRead},
	"create_task":    {fieldProjectKey, accessCreate},
	toolGuide:        {"", accessNone},
	// The WAL of the run's own project only: a run reads the state log and
	// writes its entry there; another project's WAL is refused even when the
	// task's run scope lets the run read that project.
	"wal_read":   {fieldProjectKey, accessOwnProject},
	"wal_append": {fieldProjectKey, accessOwnProject},
}

// TaskParent resolves a task key to the key of its parent ("" for a
// top-level task) and its project key, within the request's tenant.
type TaskParent func(ctx context.Context, key string) (parent, project string, err error)

// errRunScope is the refusal every out-of-scope call gets.
func errRunScope(what string) error {
	return errx.Forbidden("this token belongs to one agent run and may not " + what)
}

// runGate refuses a call of a run token that leaves the run's scope. in is
// the tool's decoded input; field names come from its JSON form.
func runGate(ctx context.Context, tool string, in any, parentOf TaskParent) error {
	tok := tokenhandlers.TokenFromContext(ctx)
	if tok == nil || !tok.IsRun() {
		return nil
	}
	if tok.RunRole != "" {
		return roleGate(ctx, tok, tool, in, parentOf)
	}
	rt, ok := runTools[tool]
	if !ok {
		return errRunScope("call " + tool)
	}
	if rt.access == accessNone {
		return nil
	}
	args, err := toolArgs(in)
	if err != nil {
		return errRunScope("call " + tool)
	}
	val, _ := args[rt.field].(string)
	// The runner moves the task to review after it pushed the branch
	// (HERO-158), so the agent's report must not do it first.
	if tool == "report_progress" && args["state"] == "ready_for_review" {
		return errRunScope("hand the task over for review: the runner does that after the push")
	}
	switch rt.access {
	case accessProject:
		return checkRunProject(ctx, tok, val, false, parentOf)
	case accessCreate:
		return checkRunCreate(ctx, tok, val, args, parentOf)
	case accessOwnProject:
		return checkRunOwnProject(ctx, tok, val, parentOf)
	case accessOwn:
		return checkRunTask(ctx, tok, val, parentOf)
	}
	if checkRunTask(ctx, tok, val, parentOf) == nil {
		return nil
	}
	// Outside the task tree: allowed by the task's project.
	if parentOf != nil {
		if _, project, err := parentOf(ctx, val); err == nil && runProjectAllowed(ctx, tok, project, rt.access == accessWrite, parentOf) {
			return nil
		}
	}
	return errRunScope("touch task " + val + " (outside " + tok.TaskKey + " and the run's projects)")
}

// toolArgs is a tool's decoded input by its JSON field names; a field that was
// not sent is absent.
func toolArgs(in any) (map[string]any, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	var args map[string]any
	err = json.Unmarshal(raw, &args)
	return args, err
}

// checkRunTask allows the run's task and its subtasks (any depth).
func checkRunTask(ctx context.Context, tok *model.Token, key string, parentOf TaskParent) error {
	seen := []string{}
	for k := key; k != ""; {
		if k == tok.TaskKey {
			return nil
		}
		if slices.Contains(seen, k) || len(seen) > 10 || parentOf == nil {
			break
		}
		seen = append(seen, k)
		parent, _, err := parentOf(ctx, k)
		if err != nil {
			break
		}
		k = parent
	}
	return errRunScope("touch task " + key + " (only " + tok.TaskKey + " and its subtasks)")
}

// checkRunProject allows a project the run may read (or, with write, write
// in). An empty key is refused: a run never lists every project.
func checkRunProject(ctx context.Context, tok *model.Token, project string, write bool, parentOf TaskParent) error {
	if project != "" && runProjectAllowed(ctx, tok, project, write, parentOf) {
		return nil
	}
	if write {
		return errRunScope("write in project " + project + " (not in the task's run scope)")
	}
	if project == "" {
		return errRunScope("list without project_key")
	}
	return errRunScope("read project " + project)
}

// runProjectAllowed: the run's own project is readable; the token's
// RunProjects are readable, and writable when marked so.
func runProjectAllowed(ctx context.Context, tok *model.Token, project string, write bool, parentOf TaskParent) bool {
	for _, p := range tok.RunProjects {
		if strings.EqualFold(p.Key, project) && (p.Write || !write) {
			return true
		}
	}
	if write || parentOf == nil {
		return false
	}
	_, own, err := parentOf(ctx, tok.TaskKey)
	return err == nil && own != "" && strings.EqualFold(own, project)
}

type parentOfKey struct{}

// withParentOf puts the server's task resolver in ctx for the run gate.
func withParentOf(ctx context.Context, f TaskParent) context.Context {
	return context.WithValue(ctx, parentOfKey{}, f)
}

func parentOfFrom(ctx context.Context) TaskParent {
	f, _ := ctx.Value(parentOfKey{}).(TaskParent)
	return f
}

// parentOf resolves a key to its parent key and its project key (the
// part of a task key before the dash).
func (s *Server) parentOf(ctx context.Context, key string) (parent, project string, err error) {
	t, err := s.cfg.Tasks.GetByKey(ctx, key)
	if err != nil {
		return "", "", err
	}
	project, _, _ = strings.Cut(t.Key, "-")
	if t.ParentTaskID == nil {
		return "", project, nil
	}
	p, err := s.cfg.Tasks.GetByID(ctx, t.ParentTaskID.Hex())
	if err != nil {
		return "", project, err
	}
	return p.Key, project, nil
}

// requireScope fails the tool call when the request's token lacks scope.
func requireScope(ctx context.Context, scope string) error {
	if !tokenhandlers.HasScope(ctx, scope) {
		return errx.Forbidden(tokenhandlers.TokenFromContext(ctx).Lacks(scope))
	}
	return nil
}
