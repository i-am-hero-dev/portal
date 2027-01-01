package mcpserver

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	taskmodel "iamhero.dev/internal/task/model"

	"iamhero.dev/pkg/utc"
)

// AssignmentView is a task's assignment that waits for a claim.
type AssignmentView struct {
	SessionID   string `json:"session_id"`
	SessionName string `json:"session_name,omitempty"`
	MessageID   string `json:"message_id,omitempty" jsonschema:"follow it with get_session_message; empty: the message was never confirmed as sent"`
	Note        string `json:"note,omitempty"`
	Step        string `json:"step,omitempty" jsonschema:"settle_text: the session settles the points of the review of the text and does not claim the task. Empty: it gets the work"`
	By          string `json:"by"`
	AssignedAt  string `json:"assigned_at"`
	ExpiresAt   string `json:"expires_at"`
	Expired     bool   `json:"expired,omitempty"`
	SessionBusy bool   `json:"session_busy,omitempty" jsonschema:"the session works on or reviews another task, so this one is its next"`
}

// ReviewHoldView is a review in progress.
type ReviewHoldView struct {
	ReviewID  string        `json:"review_id" jsonschema:"names this review in review_task and end_review"`
	SHA       string        `json:"sha"`
	PR        *ReviewPRView `json:"pull_request,omitempty" jsonschema:"the open pull request that sha is the last commit of"`
	Reviewer  string        `json:"reviewer"`
	Model     string        `json:"model,omitempty"`
	SessionID string        `json:"session_id,omitempty"`
	By        string        `json:"by"`
	StartedAt string        `json:"started_at"`
	ExpiresAt string        `json:"expires_at"`
	Expired   bool          `json:"expired,omitempty"`
	Again     string        `json:"again_reason,omitempty" jsonschema:"why the commit is reviewed once more after its verdict"`
}

// WorkInFlightIn is the work_in_flight input.
type WorkInFlightIn struct {
	ProjectKey string `json:"project_key,omitempty" jsonschema:"project key such as HERO; omit for all projects"`
}

// WorkInFlightOut lists the records, oldest task first.
type WorkInFlightOut struct {
	Tasks      []InFlightView  `json:"tasks"`
	Ended      []EndedView     `json:"ended,omitempty" jsonschema:"open tasks whose newest assignment ended in the last 24 hours, the newest end first"`
	Cut        bool            `json:"cut,omitempty" jsonschema:"there are more tasks than one call lists"`
	LimitWaits []LimitWaitView `json:"limit_waits,omitempty" jsonschema:"agents, of any project unless project_key is given, that wait for the reset of a usage limit"`
}

// InFlightView is one task with its records and who holds it.
type InFlightView struct {
	TaskKey          string          `json:"task_key"`
	Title            string          `json:"title"`
	Status           string          `json:"status"`
	ClaimedBy        string          `json:"claimed_by,omitempty"`
	OpenQuestions    int             `json:"open_questions,omitempty" jsonschema:"questions on the task without an answer, also those that are still being sorted"`
	Assignment       *AssignmentView `json:"assignment,omitempty"`
	ReviewInProgress *ReviewHoldView `json:"review_in_progress,omitempty"`
}

func assignmentView(a *taskmodel.Assignment) *AssignmentView {
	if a == nil {
		return nil
	}
	step := ""
	if a.Settle != nil {
		step = "settle_text"
	}
	return &AssignmentView{
		Step:      step,
		SessionID: a.SessionID, SessionName: a.SessionName, MessageID: a.MessageID, Note: a.Note, By: nameOrID(a.ByName, a.ByID),
		AssignedAt: a.AssignedAt.UTC().Format(time.RFC3339), ExpiresAt: a.ExpiresAt.UTC().Format(time.RFC3339), Expired: !a.ActiveAt(utc.Now()),
	}
}

func reviewHoldView(r *taskmodel.ReviewHold) *ReviewHoldView {
	if r == nil {
		return nil
	}
	return &ReviewHoldView{
		ReviewID: r.ID.Hex(),
		SHA:      r.SHA, PR: reviewPRView(r.PR), Reviewer: r.Reviewer, Model: r.Model, SessionID: r.SessionID, By: nameOrID(r.ByName, r.ByID),
		StartedAt: r.StartedAt.UTC().Format(time.RFC3339), ExpiresAt: r.ExpiresAt.UTC().Format(time.RFC3339), Expired: !r.ActiveAt(utc.Now()), Again: r.Again,
	}
}

func inFlightView(t *taskmodel.Task) InFlightView {
	v := InFlightView{
		TaskKey: t.Key, Title: t.Title, Status: t.Status,
		Assignment: assignmentView(t.Assignment), ReviewInProgress: reviewHoldView(t.ReviewHold),
	}
	for i := range t.Questions {
		if t.Questions[i].Open() {
			v.OpenQuestions++
		}
	}
	if t.Claim.ActiveAt(utc.Now()) {
		v.ClaimedBy = nameOrID(t.Claim.ActorName, t.Claim.ActorID)
	}
	return v
}

func nameOrID(name, id string) string {
	if name != "" {
		return name
	}
	return id
}

// markBusy says of each waiting assignment whether its session is on something else. views
// are those of tasks, in the same order.
func (s *Server) markBusy(ctx context.Context, tasks []*taskmodel.Task, views []InFlightView) error {
	if s.orchestrators == nil {
		return nil
	}
	var sessions []string
	var handed []bson.ObjectID
	for i := range views {
		if a := views[i].Assignment; a != nil && !a.Expired {
			sessions, handed = append(sessions, a.SessionID), append(handed, tasks[i].ID)
		}
	}
	if len(sessions) == 0 {
		return nil
	}
	busy, err := s.orchestrators.AtWork(ctx, sessions, handed)
	if err != nil {
		return err
	}
	for i := range views {
		if a := views[i].Assignment; a != nil && !a.Expired {
			a.SessionBusy = busy[a.SessionID]
		}
	}
	return nil
}
