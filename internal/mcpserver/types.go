// Package mcpserver — types.go defines tool inputs and outputs. Field names
// are snake_case (what models expect from JSON tools); descriptions come from
// the jsonschema tags and end up in the tool schemas.
package mcpserver

import (
	"context"
	"net/url"
	"strings"
	"time"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// ProjectView is a project as tools return it.
type ProjectView struct {
	ID          string `json:"id"`
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// TaskView is a task as tools return it. IDs of related tasks are resolved
// to keys so the agent can pass them straight back to other tools.
type TaskView struct {
	Key string `json:"key"`
	// URL is the task's web page, to hand to a person (HERO-132).
	URL         string `json:"url,omitempty"`
	ID          string `json:"id"`
	ProjectKey  string `json:"project_key"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Status      string `json:"status"`
	// CancelReason is set while the task is cancelled.
	CancelReason string `json:"cancel_reason,omitempty"`
	// Tier is the task's tier block, set by get_task for tasks of a project
	// with a confirmed repo (see tools_task_tier.go).
	Tier *TaskTierView `json:"tier,omitempty"`
	// PRDReview is the check of a task an agent created against the project
	// PRD (see tools_prd_review.go); set by get_task, nil when none applies.
	PRDReview *PRDReviewView `json:"prd_review,omitempty"`
	Type      string         `json:"type"`
	Priority  string         `json:"priority"`
	ParentKey string         `json:"parent_key,omitempty"`
	// AssigneeID is the user id of the person responsible for the task;
	// Assignee is their name (get_task only). Not the claim: see update_task.
	AssigneeID string          `json:"assignee_id,omitempty"`
	Assignee   string          `json:"assignee,omitempty"`
	Tags       []model.TagPair `json:"tags,omitempty"`
	DependsOn  []string        `json:"depends_on,omitempty"`
	Links      []LinkIO        `json:"links,omitempty"`
	// Scenarios (get_task and the write tools) are the author's acceptance
	// scenarios (HERO-139).
	Scenarios []ScenarioView `json:"scenarios,omitempty"`
	// Questions wait for (or carry) the owner's answer (ask_owner).
	Questions []QuestionView `json:"questions,omitempty"`
	// RunScope: extra projects an agent run on the task may reach (HERO-286).
	RunScope []RunScopeIO `json:"run_scope,omitempty"`
	// Source is set by get_task/create/update when the task has an origin.
	Source     *SourceIO `json:"source,omitempty"`
	DeferUntil string    `json:"defer_until,omitempty"`
	DueAt      string    `json:"due_at,omitempty"`
	Flagged    bool      `json:"flagged,omitempty"`
	ClaimedBy  string    `json:"claimed_by,omitempty"`
	ClaimUntil string    `json:"claim_until,omitempty"`
	UpdatedAt  string    `json:"updated_at"`
	// AgentActivity is set by get_task when a hooked agent session was
	// ever bound to the task.
	AgentActivity *AgentActivityView `json:"agent_activity,omitempty"`
	// StatusHistory (get_task only) is the last status changes, newest
	// first, with who made them; ClaimLog the last claims and releases.
	StatusHistory []StatusChangeView `json:"status_history,omitempty"`
	ClaimLog      []ClaimEventView   `json:"claim_log,omitempty"`
	// Attachments (get_task only) are the task's files; ProjectFiles the
	// files shared by its project. Fetch one with attachment_download_url.
	Attachments  []AttachmentView `json:"attachments,omitempty"`
	ProjectFiles []AttachmentView `json:"project_files,omitempty"`
	// Pages (get_task only) are the HTML pages published to the task; read
	// their answers with get_page_answers.
	Pages []PageView `json:"pages,omitempty"`
	// Highlights are passages the owner marked while reading (description
	// or an attachment): what they found important.
	Highlights []HighlightView `json:"highlights,omitempty"`
	// ScheduledMessages (get_task only) are the task's messages queued for
	// a Claude Code session at a set time.
	ScheduledMessages []ScheduledMessageView `json:"scheduled_messages,omitempty"`
}

// ListProjectsOut is the list_projects result.
type ListProjectsOut struct {
	Projects []ProjectView `json:"projects"`
}

// ListTasksIn filters list_tasks.
type ListTasksIn struct {
	ProjectKey string `json:"project_key,omitempty" jsonschema:"project key such as HERO; omit to list all projects"`
	Status     string `json:"status,omitempty" jsonschema:"only tasks in this status, e.g. todo or in_progress"`
	Tag        string `json:"tag,omitempty" jsonschema:"only tasks with this tag: key (home, errands also matches errands/hardware) or key:value (person:sasha)"`
	OpenOnly   bool   `json:"open_only,omitempty" jsonschema:"hide done and cancelled tasks"`
	View       string `json:"view,omitempty" jsonschema:"GTD view: available (next actions), today, flagged, overdue, due_soon, someday (parked ideas); overrides status/open_only"`
	Unclaimed  bool   `json:"unclaimed,omitempty" jsonschema:"with view: hide tasks another agent has claimed"`
	Tier       string `json:"tier,omitempty" jsonschema:"only tasks whose effective tier is this name (fix, contract...); unknown = tasks whose tier is not known for gating (pending diff, no tier, no repo). A name also matches a task whose diff is pending or unavailable by its predicted name, although such a task is unknown for gating: combine with the get_task known flag before relying on it"`
}

// ListTasksOut is the list_tasks result (descriptions omitted for size).
type ListTasksOut struct {
	Tasks []TaskView `json:"tasks"`
}

// TaskKeyIn identifies one task.
type TaskKeyIn struct {
	TaskKey string `json:"task_key" jsonschema:"task key such as HERO-12"`
}

// TaskOut wraps one task.
type TaskOut struct {
	Task TaskView `json:"task"`
	// Related is set by get_task only: up to 5 tasks with similar words, shared
	// links, tags or parent (HERO-15).
	Related []SearchHitView `json:"related,omitempty"`
	// Comments is set by get_task with comments:true only, newest first.
	Comments []CommentView `json:"comments,omitempty"`
	// Run is set by get_task only: the task's newest agent run (HERO-160).
	Run *RunView `json:"run,omitempty"`
	// Reviews is set by get_task: every structured review, newest first
	// (HERO-225), whether or not comments were asked for.
	Reviews []ReviewView `json:"reviews,omitempty"`
}

// projectIndex maps project IDs to keys for TaskView.ProjectKey.
type projectIndex map[string]*projectmodel.Project

func (s *Server) loadProjects(ctx context.Context) (projectIndex, error) {
	list, err := s.cfg.Projects.List(ctx)
	if err != nil {
		return nil, err
	}
	idx := make(projectIndex, len(list))
	for _, p := range list {
		idx[p.ID.Hex()] = p
	}
	return idx, nil
}

// byKey finds a project by key, case-insensitively.
func (idx projectIndex) byKey(key string) *projectmodel.Project {
	for _, p := range idx {
		if strings.EqualFold(p.Key, key) {
			return p
		}
	}
	return nil
}

// view converts a task; relatedKey resolves IDs of parent/dependencies.
func (s *Server) view(ctx context.Context, t *model.Task, idx projectIndex, withDetails bool) TaskView {
	v := TaskView{
		Key: t.Key, ID: t.ID.Hex(), Title: t.Title, Status: t.Status, CancelReason: t.CancelReason, Type: t.Type,
		Priority: t.Priority, Tags: t.Tags, UpdatedAt: t.UpdatedAt.Format("2006-01-02T15:04:05Z"),
	}
	v.Flagged = t.Flagged
	if t.AssigneeID != nil {
		v.AssigneeID = *t.AssigneeID
	}
	if s.cfg.BaseURL != "" {
		v.URL = s.cfg.BaseURL + "/t/" + url.PathEscape(t.Key)
	}
	if t.Claim.ActiveAt(utc.Now()) {
		v.ClaimedBy = t.Claim.ActorName
		if v.ClaimedBy == "" {
			v.ClaimedBy = t.Claim.ActorID
		}
		v.ClaimUntil = t.Claim.ExpiresAt.Format(time.RFC3339)
	}
	if t.DeferUntil != nil {
		v.DeferUntil = t.DeferUntil.Format(time.RFC3339)
	}
	if t.DueAt != nil {
		v.DueAt = t.DueAt.Format(time.RFC3339)
	}
	if p, ok := idx[t.ProjectID.Hex()]; ok {
		v.ProjectKey = p.Key
	}
	if !withDetails {
		return v
	}
	v.Description = t.Description
	v.Assignee = s.assigneeName(ctx, v.AssigneeID)
	v.AgentActivity = s.agentActivity(ctx, t.ID)
	v.Links = fromModelLinks(t.Links)
	v.Source = fromModelSource(t.Source)
	v.Tier = s.tierView(ctx, t)
	v.PRDReview = prdReviewView(t)
	v.Scenarios = scenariosView(t)
	v.Questions = questionsView(t)
	v.RunScope = runScopeView(t)
	v.StatusHistory, v.ClaimLog = statusHistoryView(t.StatusHistory), claimLogView(t.ClaimLog)
	v.Attachments, v.ProjectFiles = s.attachmentsView(ctx, t)
	v.Pages = s.pagesView(ctx, t)
	v.Highlights = s.highlightsView(ctx, t)
	v.ScheduledMessages = s.scheduledMessagesView(ctx, t)
	if t.ParentTaskID != nil {
		if parent, err := s.cfg.Tasks.GetByID(ctx, t.ParentTaskID.Hex()); err == nil {
			v.ParentKey = parent.Key
		}
	}
	for _, id := range t.DependsOn {
		if dep, err := s.cfg.Tasks.GetByID(ctx, id.Hex()); err == nil {
			v.DependsOn = append(v.DependsOn, dep.Key)
		}
	}
	return v
}
