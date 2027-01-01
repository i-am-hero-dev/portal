// Package mcpserver — tools_write.go registers the tools that change data.
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// CreateTaskIn is the create_task input.
type CreateTaskIn struct {
	SeparateFrom   []string  `json:"separate_from,omitempty" jsonschema:"only after a similarity warning: all task keys returned by the check"`
	SeparateReason string    `json:"separate_reason,omitempty" jsonschema:"why separate work is needed, 1–500 characters, added to the task description"`
	ProjectKey     string    `json:"project_key" jsonschema:"project key such as HERO"`
	Title          string    `json:"title" jsonschema:"short task title, max 200 characters"`
	Description    string    `json:"description,omitempty" jsonschema:"markdown description"`
	FailedCommit   string    `json:"failed_commit,omitempty" jsonschema:"for a task about a red check, build or deploy: the commit of the default branch where it failed, 7 digits or more. iamhero adds to the description what failed there, with the failing tests and their first errors, so nobody has to open the log"`
	Type           string    `json:"type,omitempty" jsonschema:"feature, bug, refactor, chore (default), research or docs"`
	Priority       string    `json:"priority,omitempty" jsonschema:"low, medium (default), high or critical"`
	ParentKey      string    `json:"parent_key,omitempty" jsonschema:"make this a subtask of the given task key"`
	Tags           []string  `json:"tags,omitempty" jsonschema:"tags as key or key:value, e.g. home or client:acme; a key may repeat (person:a, person:b)"`
	DependsOn      []string  `json:"depends_on,omitempty" jsonschema:"task keys that must be done first"`
	DeferUntil     string    `json:"defer_until,omitempty" jsonschema:"hide until this date, YYYY-MM-DD or RFC3339; not after due_at"`
	DeferReason    string    `json:"defer_reason,omitempty" jsonschema:"with defer_until: what the task waits for, one short line the owner sees on the project page, max 200 characters"`
	DueAt          string    `json:"due_at,omitempty" jsonschema:"deadline, YYYY-MM-DD or RFC3339"`
	Flagged        bool      `json:"flagged,omitempty"`
	Assignee       string    `json:"assignee,omitempty" jsonschema:"the person responsible: a member's name or user id (see get_task assignee). Not the claim; omit for unassigned"`
	Links          []LinkIO  `json:"links,omitempty" jsonschema:"what to read first, max 20"`
	Source         *SourceIO `json:"source,omitempty" jsonschema:"where the task came from: meeting, quote, position in the recording"`
	SessionID      string    `json:"session_id,omitempty" jsonschema:"your own session id, for a client that does not name its session itself (Codex, Pi): the task then says which session created it. Claude Code can leave it out"`
	Scenarios      []string  `json:"scenarios,omitempty" jsonschema:"acceptance scenarios, Gherkin text each (see guide topic scenarios); the agent that later claims the task cannot change them"`
	OwnerAsked     string    `json:"owner_asked,omitempty" jsonschema:"only when the owner explicitly asked for this task: a short quote of the request (max 500 characters). It does NOT skip the review against the project PRD: it is stored as your unverified claim, shown to the reviewer as such and listed for the owner, and the task stays locked until the verdict. Never set it for a task you thought of yourself"`
}

// UpdateTaskIn is the update_task input; omitted fields stay unchanged.
type UpdateTaskIn struct {
	TaskKey        string        `json:"task_key" jsonschema:"task key such as HERO-12"`
	Title          *string       `json:"title,omitempty"`
	Description    *string       `json:"description,omitempty" jsonschema:"replaces the whole description; previous text is kept in history"`
	Status         *string       `json:"status,omitempty" jsonschema:"new status; must be allowed by the project workflow, or cancelled (needs reason; any status, reactivate by setting a workflow status), or hold (it waits for something: say what in reason, see hold_kind; the workflow status stays), or review (in a project that works through pull requests only report_progress moves a task there), or someday (an idea nobody committed to: hidden from next actions, not claimable; reason required from in_progress/review; set a workflow status such as todo to commit to it)"`
	Reason         *string       `json:"reason,omitempty" jsonschema:"why the task is cancelled (required with cancelled), what it waits for (with hold) or parked (required with someday from in_progress/review)"`
	Priority       *string       `json:"priority,omitempty"`
	Type           *string       `json:"type,omitempty"`
	DependsOn      *[]string     `json:"depends_on,omitempty" jsonschema:"replace dependencies with these task keys; [] clears"`
	Links          *[]LinkIO     `json:"links,omitempty" jsonschema:"replace the whole link list; [] clears; omit to keep"`
	Source         *SourceIO     `json:"source,omitempty" jsonschema:"replace the task source (send the whole object); omit to keep"`
	ClearSource    bool          `json:"clear_source,omitempty" jsonschema:"remove the task source"`
	HandOverAnyway bool          `json:"hand_over_anyway,omitempty" jsonschema:"with status review: hand over although some scenarios are not answered by the latest report"`
	Scenarios      *[]ScenarioIn `json:"scenarios,omitempty" jsonschema:"replace the acceptance scenarios: send each kept one with its id, new ones without; [] removes all; omit to keep. Refused for the agent holding the claim"`
	DeferUntil     *string       `json:"defer_until,omitempty" jsonschema:"YYYY-MM-DD or RFC3339; empty string clears; not after due_at"`
	DeferReason    *string       `json:"defer_reason,omitempty" jsonschema:"what the deferred task waits for, one short line the owner sees on the project page, max 200 characters; empty string clears; goes away when defer_until is cleared"`
	HoldKind       string        `json:"hold_kind,omitempty" jsonschema:"required with status hold: deploy, prod_window, task, decision or other"`
	HoldRef        string        `json:"hold_ref,omitempty" jsonschema:"with status hold: the commit that has to be live (deploy), the key of the open task (task), or the id of the decision comment or question that has no answer yet (decision)"`
	HoldUntil      string        `json:"hold_until,omitempty" jsonschema:"with status hold: YYYY-MM-DD or RFC3339, the hold ends by itself then; required for prod_window"`
	LiftHold       *string       `json:"lift_hold,omitempty" jsonschema:"take the task off hold: one line saying why it no longer waits; the owner sees it in the history"`
	DueAt          *string       `json:"due_at,omitempty" jsonschema:"YYYY-MM-DD or RFC3339; empty string clears"`
	Flagged        *bool         `json:"flagged,omitempty"`
	Assignee       *string       `json:"assignee,omitempty" jsonschema:"the person responsible: a member's name or user id; empty string clears; omit to keep. Not the claim"`
	ParentKey      *string       `json:"parent_key,omitempty" jsonschema:"move the task (with its subtasks) under this task key, same project; empty string detaches it to the top level; omit to keep"`
	RepeatEvery    int           `json:"repeat_every,omitempty" jsonschema:"make the task repeat every N units after completion"`
	RepeatUnit     string        `json:"repeat_unit,omitempty" jsonschema:"day, week, month or year"`
	RepeatFrom     string        `json:"repeat_from,omitempty" jsonschema:"due (fixed schedule, default) or completion"`
	ClearRepeat    bool          `json:"clear_repeat,omitempty" jsonschema:"stop repeating"`
	RunScope       *[]RunScopeIO `json:"run_scope,omitempty" jsonschema:"extra projects an agent run on this task may reach; owner token only; [] clears; omit to keep"`
}

// TagIn is the set_tag / remove_tag input.
type TagIn struct {
	TaskKey string `json:"task_key" jsonschema:"task key such as HERO-12"`
	Key     string `json:"key" jsonschema:"tag key, e.g. home"`
	Value   string `json:"value,omitempty" jsonschema:"optional value; remove_tag with a value removes only that value, without it every value of the key"`
}

func (s *Server) registerWriteTools() {
	addTool(s.mcp, &mcp.Tool{Name: "create_task", Description: "Create a task in a project. Example: {\"project_key\":\"HERO\",\"title\":\"Fix login redirect\",\"type\":\"bug\",\"tags\":[\"computer\"],\"due_at\":\"2026-12-01\"}; add parent_key for a subtask." + createLinksHint + sourceHint}, s.createTask)
	addTool(s.mcp, &mcp.Tool{Name: "update_task", Description: "Change a task: only the fields you pass change. Examples: {\"task_key\":\"HERO-12\",\"status\":\"in_progress\"}, {\"task_key\":\"HERO-13\",\"depends_on\":[\"HERO-12\"]}, {\"task_key\":\"HERO-12\",\"due_at\":\"\"} clears the due date, {\"task_key\":\"HERO-13\",\"parent_key\":\"HERO-20\"} moves it under HERO-20 (\"\" detaches)." + updateLinksHint + updateSourceHint + updateRunScopeHint}, s.updateTask)
	addTool(s.mcp, &mcp.Tool{Name: "comment_task", Description: "Add a comment to a task (markdown). type: note (default), progress, blocker, review, design (what you will build, before the code) or decision (what you think about a decision, see ask_owner). Example: {\"task_key\":\"HERO-12\",\"type\":\"progress\",\"body\":\"API done, UI next\"}. For a hand-over use report_progress."}, s.commentTask)
	addTool(s.mcp, &mcp.Tool{Name: "set_tag", Description: "Add a tag to a task. A key may hold several values: person:a and person:b both stay (to change a value, remove_tag the old one). Examples: {\"task_key\":\"HERO-12\",\"key\":\"home\"}, {\"task_key\":\"HERO-12\",\"key\":\"client\",\"value\":\"acme\"}."}, s.setTag)
	addTool(s.mcp, &mcp.Tool{Name: "remove_tag", Description: "Remove a tag: with value only that value, without it every value of the key. Examples: {\"task_key\":\"HERO-12\",\"key\":\"person\",\"value\":\"anna\"}, {\"task_key\":\"HERO-12\",\"key\":\"client\"}."}, s.removeTag)
	addTool(s.mcp, &mcp.Tool{
		Name:        "claim_task",
		Description: "Claim a task before working on it so other agents skip it. A todo task moves to in_progress. Lasts ttl_minutes (default 30); call again to renew. Fails if another agent holds it. Pass your own session_id (from the iamhero messages you get) so the task is linked to your session: the owner's later comments and answers then reach you even after release_task.",
	}, s.claimTask)
	addTool(s.mcp, &mcp.Tool{Name: "release_task", Description: "Release your claim on a task when you stop working on it. Pass the session_id you gave claim_task."}, s.releaseTask)
	s.addQuestionTool()
	s.addProdCheckTool()
	s.addRunTools()
	s.addVerifyTemplateTools()
	if s.cfg.Merger != nil {
		addTool(s.mcp, &mcp.Tool{
			Name:        "merge_tasks",
			Description: "Merge duplicate tasks into one: descriptions and tags move to the target, the sources are removed.",
		}, s.mergeTasks)
	}
}

// MergeTasksIn is the merge_tasks input.
type MergeTasksIn struct {
	TargetKey  string   `json:"target_key" jsonschema:"task that remains, e.g. HERO-3"`
	SourceKeys []string `json:"source_keys" jsonschema:"duplicate tasks folded into the target"`
}

func (s *Server) mergeTasks(ctx context.Context, _ *mcp.CallToolRequest, in MergeTasksIn) (*mcp.CallToolResult, TaskOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, TaskOut{}, err
	}
	target, err := s.cfg.Tasks.GetByKey(ctx, in.TargetKey)
	if err != nil {
		return nil, TaskOut{}, err
	}
	ids := make([]string, 0, len(in.SourceKeys))
	for _, key := range in.SourceKeys {
		src, err := s.cfg.Tasks.GetByKey(ctx, key)
		if err != nil {
			return nil, TaskOut{}, err
		}
		ids = append(ids, src.ID.Hex())
	}
	if _, err := s.cfg.Merger.Merge(ctx, target.ID.Hex(), ids); err != nil {
		return nil, TaskOut{}, err
	}
	return s.taskOut(ctx, target.Key)
}

func (s *Server) updateTask(ctx context.Context, _ *mcp.CallToolRequest, in UpdateTaskIn) (*mcp.CallToolResult, TaskOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, TaskOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, TaskOut{}, err
	}
	if err = s.checkRoleClose(ctx, t); err != nil {
		return nil, TaskOut{}, err
	}
	// Checked first: a refused run_scope or scenario list must not leave
	// the other fields (or a move) stored.
	if in.RunScope != nil {
		if err = requireOwnerTokenFor(ctx, "change a task's run scope"); err != nil {
			return nil, TaskOut{}, err
		}
		if err = s.checkRunScope(ctx, *in.RunScope); err != nil {
			return nil, TaskOut{}, err
		}
	}
	if in.Scenarios != nil {
		if err = s.checkScenarios(ctx, t.ID.Hex(), scenarioInputs(*in.Scenarios)); err != nil {
			return nil, TaskOut{}, err
		}
	}
	upd := &task.UpdateInput{
		Title: in.Title, Description: in.Description, Status: in.Status, Reason: in.Reason, Priority: in.Priority, Type: in.Type,
		DeferUntil: in.DeferUntil, DeferReason: in.DeferReason, DueAt: in.DueAt, Flagged: in.Flagged, ClearRepeat: in.ClearRepeat, AssigneeID: in.Assignee,
		HandOverUnreported: in.HandOverAnyway, LeaveParent: isOrchestrator(ctx),
	}
	setHold(upd, &in)
	if in.Links != nil {
		links := toModelLinks(*in.Links)
		upd.Links = &links
	}
	if upd.Source, err = s.checkedSource(ctx, in.Source, derefLinks(in.Links), t); err != nil {
		return nil, TaskOut{}, err
	}
	upd.ClearSource = in.ClearSource
	if in.RepeatEvery > 0 {
		upd.Repeat = &taskmodel.RepeatRule{Every: in.RepeatEvery, Unit: in.RepeatUnit, From: in.RepeatFrom}
	}
	if in.DependsOn != nil {
		if upd.DependsOn, err = s.resolveKeys(ctx, *in.DependsOn); err != nil {
			return nil, TaskOut{}, err
		}
	}
	// A move goes in the same Update as the other fields: everything is
	// checked before anything is stored, so a refused field (or a refused
	// move: cycle, other project) leaves the task, its parents and the
	// history as they were. Only the mover writes the "Parent: A → B" line.
	if in.ParentKey != nil {
		pid, pErr := s.parentID(ctx, *in.ParentKey)
		if pErr != nil {
			return nil, TaskOut{}, pErr
		}
		upd.ParentTaskID = &pid
		if _, err := s.cfg.Mover.Update(ctx, t.ID.Hex(), upd); err != nil {
			return nil, TaskOut{}, err
		}
	} else if _, err := s.cfg.Tasks.Update(ctx, t.ID.Hex(), upd); err != nil {
		return nil, TaskOut{}, err
	}
	if in.Scenarios != nil {
		if err := s.setScenarios(ctx, t.ID.Hex(), scenarioInputs(*in.Scenarios)); err != nil {
			return nil, TaskOut{}, err
		}
	}
	if in.RunScope != nil {
		if err := s.setRunScope(ctx, t.ID.Hex(), *in.RunScope); err != nil {
			return nil, TaskOut{}, err
		}
	}
	return s.taskOutWithHold(ctx, t.Key)
}

func (s *Server) commentTask(ctx context.Context, _ *mcp.CallToolRequest, in CommentTaskIn) (*mcp.CallToolResult, CommentOut, error) {
	if answersDecision(ctx) {
		ctx, _ = reviewRun(ctx)
	} else if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, CommentOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, CommentOut{}, err
	}
	c, err := s.cfg.Comments.CreateTyped(ctx, t.ID.Hex(), in.Body, in.Type)
	if err != nil {
		return nil, CommentOut{}, err
	}
	return nil, CommentOut{CommentID: c.ID.Hex()}, nil
}

func (s *Server) setTag(ctx context.Context, _ *mcp.CallToolRequest, in TagIn) (*mcp.CallToolResult, TaskOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, TaskOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, TaskOut{}, err
	}
	if _, err := s.cfg.Tasks.SetTag(ctx, t.ID.Hex(), in.Key, in.Value); err != nil {
		return nil, TaskOut{}, err
	}
	return s.taskOut(ctx, t.Key)
}

func (s *Server) removeTag(ctx context.Context, _ *mcp.CallToolRequest, in TagIn) (*mcp.CallToolResult, TaskOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, TaskOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, TaskOut{}, err
	}
	ref := in.Key
	if in.Value != "" {
		ref += ":" + in.Value
	}
	if _, err := s.cfg.Tasks.RemoveTag(ctx, t.ID.Hex(), ref); err != nil {
		return nil, TaskOut{}, err
	}
	return s.taskOut(ctx, t.Key)
}
