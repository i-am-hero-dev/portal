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
	// DeferReason: what the deferred task waits for.
	DeferReason string `json:"defer_reason,omitempty"`
	DueAt       string `json:"due_at,omitempty"`
	Flagged     bool   `json:"flagged,omitempty"`
	ClaimedBy   string `json:"claimed_by,omitempty"`
	ClaimUntil  string `json:"claim_until,omitempty"`
	// ClaimWaitsFor: the holder does nothing on it but wait for this.
	ClaimWaitsFor string `json:"claim_waits_for,omitempty"`
	UpdatedAt     string `json:"updated_at"`
	// CreatedAt is RFC3339; CreatedBy is an agent with its session, "you", the system part or
	// "unknown". Set by get_task and by list_tasks with task_keys or a created_ filter; the view
	// available has the time alone.
	CreatedAt        string `json:"created_at,omitempty"`
	CreatedBy        string `json:"created_by,omitempty"`
	CreatedByType    string `json:"created_by_type,omitempty"`
	CollectsFindings bool   `json:"collects_findings,omitempty"`
	// Expired ones of the assignment and the review are left out (work_in_flight has them).
	Assignment       *AssignmentView    `json:"assignment,omitempty"`
	LastAssignment   *AssignmentEndView `json:"assignment_ended,omitempty"`
	ReviewInProgress *ReviewHoldView    `json:"review_in_progress,omitempty"`
	// TextReview is the review of the text before the first hand-out.
	TextReview *ReadingView `json:"text_review,omitempty"`
	// ReviewWaits (get_task, list_tasks) is what a task in review with an ok
	// verdict still waits for: "ok, waits for DEMO-12 and you".
	ReviewWaits string `json:"review_waits,omitempty"`
	// Hold (get_task, list_tasks, claim_task, update_task) is set while the
	// task is on hold: its status is then hold.
	Hold *HoldView `json:"hold,omitempty"`
	// Standing (list_tasks with status review or hold) is how far the task has got.
	Standing *StandingView `json:"standing,omitempty"`
	// HoldLog (get_task only) is who put the task on hold by hand and who
	// lifted a hold and why, newest first.
	HoldLog []HoldChangeView `json:"hold_log,omitempty"`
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

// TaskKeyIn identifies one task.
type TaskKeyIn struct {
	TaskKey string `json:"task_key" jsonschema:"task key such as HERO-12"`
}

// TaskOut wraps one task.
type TaskOut struct {
	Task             TaskView `json:"task"`
	SessionNote      string   `json:"session_note,omitempty"` // unknown session in claim_task or create_task
	DuplicateWarning string   `json:"duplicate_warning,omitempty" jsonschema:"task was created with an incomplete or unavailable duplicate check"`
	// Related is set by get_task only: up to 5 tasks with similar words, shared
	// links, tags or parent (HERO-15).
	Related []SearchHitView `json:"related,omitempty"`
	// Checks is set by get_task: the tasks that check this one (links of kind
	// checks), open ones first.
	Checks []CheckView `json:"checks,omitempty"`
	// Comments is set by get_task with comments:true only, newest first.
	Comments []CommentView `json:"comments,omitempty"`
	// CommentsOlder is how many comments older than those there are (comments_before).
	CommentsOlder int `json:"comments_older,omitempty"`
	// Brief is set by get_task with view brief; the fields below are then empty but ci.
	Brief *BriefView `json:"brief,omitempty"`
	// Run is set by get_task only: the task's newest agent run (HERO-160).
	Run *RunView `json:"run,omitempty"`
	// Reviews is set by get_task: every structured review, newest first
	// (HERO-225), whether or not comments were asked for.
	Reviews []ReviewView `json:"reviews,omitempty"`
	// Spend is set by get_task when something ran on the task: what its runs
	// and its share of sessions cost.
	Spend *SpendView `json:"spend,omitempty"`
	// Estimate is set by get_task for an open task with a tier: what the done
	// tasks of the same tier cost, one entry per tier in force.
	Estimate []EstimateView `json:"estimate,omitempty"`
	// Reactions is set by get_task: the reviews a hand-over started by itself,
	// the newest first.
	Reactions []ReactionView `json:"reactions,omitempty"`
	// Testing: tests of a commit of the task wait or run; its review comes after them.
	Testing bool       `json:"testing,omitempty"`
	Tests   []TestView `json:"tests,omitempty"`
	CI      []CIView   `json:"ci,omitempty"` // set by get_task: how the check of each pull request ended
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
		Key: t.Key, ID: t.ID.Hex(), Title: t.Title, Status: t.Status, Hold: holdView(t), CancelReason: t.CancelReason, Type: t.Type,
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
		v.ClaimedBy = nameOrID(t.Claim.ActorName, t.Claim.ActorID)
		v.ClaimUntil = t.Claim.ExpiresAt.Format(time.RFC3339)
		if t.Claim.Waits != nil {
			v.ClaimWaitsFor = t.Claim.Waits.For
		}
	}
	if t.Assignment.ActiveAt(utc.Now()) {
		v.Assignment = assignmentView(t.Assignment)
	}
	if t.ReviewHold.ActiveAt(utc.Now()) {
		v.ReviewInProgress = reviewHoldView(t.ReviewHold)
	}
	v.TextReview = readingView(t, t.Reading)
	if t.DeferUntil != nil {
		v.DeferUntil, v.DeferReason = t.DeferUntil.Format(time.RFC3339), t.DeferReason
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
	setCreated(&v, t)
	if v.TextReview != nil && t.Reading.ActiveAt(utc.Now()) {
		v.TextReview.Text = t.Reading.Text
	}
	v.Description = t.Description
	v.Links = fromModelLinks(t.Links)
	v.Source = fromModelSource(t.Source)
	v.PRDReview = prdReviewView(t)
	v.Scenarios = scenariosView(t)
	v.Questions = questionsView(t)
	v.RunScope = runScopeView(t)
	v.HoldLog = holdLogView(t.HeldLog)
	v.StatusHistory, v.ClaimLog = statusHistoryView(t.StatusHistory), claimLogView(t.ClaimLog)
	together(
		func() { v.Assignee = s.assigneeName(ctx, v.AssigneeID) },
		func() { v.AgentActivity = s.agentActivity(ctx, t.ID) },
		func() { v.Tier = s.tierView(ctx, t) },
		func() { s.addLinkFiles(ctx, t, v.Links) },
		func() { v.Attachments, v.ProjectFiles = s.attachmentsView(ctx, t) },
		func() { v.Pages = s.pagesView(ctx, t) },
		func() { v.Highlights = s.highlightsView(ctx, t) },
		func() { v.ScheduledMessages = s.scheduledMessagesView(ctx, t) },
		func() { s.taskLinkKeys(ctx, t, &v) }, // the parent and the dependencies
	)
	return v
}
