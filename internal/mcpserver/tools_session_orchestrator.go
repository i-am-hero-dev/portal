// Package mcpserver — tools_session_orchestrator.go: the hosted orchestrator of a project in
// list_sessions and send_session_message. It is a run on a runner and no hook reports it, so
// it is read from the runs; a message to it is kept by project.
package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// queryOrchestrator in to.query means the orchestrator, not a session with such a name.
const queryOrchestrator = "orchestrator"

// hostedOrchestrator is an orchestrator run of the caller's person as a session.
type hostedOrchestrator struct {
	row     model.SessionRow
	project string // its key
	live    bool
}

// orchestratorTarget is who a message to an orchestrator goes to.
type orchestratorTarget struct {
	sessionID string // "" when no session of it is live
	project   string
}

// hostedOrchestrators reads the orchestrator runs of the last days, of one project or with ""
// of all, that the caller's person hosts and the caller may see. older bounds the runs that are
// over, of every kind; 0 is all of them.
func (s *Server) hostedOrchestrators(ctx context.Context, project string, older int64) ([]hostedOrchestrator, error) {
	if s.cfg.HostedRuns == nil || s.orchestrators == nil {
		return nil, nil
	}
	now := utc.Now()
	runs, err := s.cfg.HostedRuns.RecentHosted(ctx, project, now, now.Add(-agentevent.HostedWindow), older)
	if err != nil {
		return nil, fmt.Errorf("read the orchestrator sessions: %w", err)
	}
	runs = slices.DeleteFunc(runs, func(r *runnermodel.Run) bool { return r.Orchestrator == nil })
	if len(runs) == 0 {
		return nil, nil
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, err
	}
	var out []hostedOrchestrator
	for _, r := range runs {
		if p := idx.byKey(r.Orchestrator.ProjectKey); p != nil {
			o := hostedOrchestrator{project: p.Key, live: runnermodel.IsLive(r.State), row: model.SessionRow{
				Projects: []model.ProjectRef{{ID: p.ID, Key: p.Key}}, ProjectsKnown: true, State: model.LivenessIdle,
			}}
			o.row.SessionID, o.row.Name, o.row.Machine, o.row.LastEventAt = r.SessionID, "orchestrator of "+p.Key, r.RunnerName, r.UpdatedAt
			if o.row.SessionID == "" {
				o.row.SessionID = r.ID.Hex() // the agent has not said its own yet
			}
			if r.State == runnermodel.RunRunning {
				o.row.State = model.LivenessActive
			}
			if r.LastBeatAt != nil && r.LastBeatAt.After(o.row.LastEventAt) {
				o.row.LastEventAt = *r.LastBeatAt
			}
			out = append(out, o)
		}
	}
	return out, nil
}

// orchestratorViews are the live orchestrators for list_sessions. A run does not see itself.
func (s *Server) orchestratorViews(ctx context.Context, project string, f SessionFilter) ([]ConnectedSessionView, error) {
	if isOrchestrator(ctx) {
		return nil, nil
	}
	all, err := s.hostedOrchestrators(ctx, project, agentevent.MaxHosted)
	if err != nil {
		return nil, err
	}
	var out []ConnectedSessionView
	for i := range all {
		if o := &all[i]; o.live && f.matches(&o.row, false) {
			out = append(out, ConnectedSessionView{
				SessionID: o.row.SessionID, Name: o.row.Name, State: string(o.row.State), Machine: o.row.Machine,
				LastAt: o.row.LastEventAt.UTC().Format(time.RFC3339), Projects: []string{o.project}, Orchestrator: true,
			})
		}
	}
	return out, nil
}

// findOrchestrator tells whether the message is for an orchestrator: by the id of a session of
// it, also a replaced one, or by to with the query "orchestrator". nil: it is not.
// project is the key of the project the message is about, "" when it names none.
func (s *Server) findOrchestrator(ctx context.Context, in *SendSessionMessageIn, project string) (*orchestratorTarget, error) {
	if s.cfg.HostedRuns == nil || s.orchestrators == nil {
		return nil, nil //nolint:nilnil // this server knows of none
	}
	byName := in.SessionID == "" && in.To != nil && strings.EqualFold(strings.TrimSpace(in.To.Query), queryOrchestrator)
	if !byName {
		id := strings.TrimSpace(in.SessionID)
		if id == "" {
			return nil, nil //nolint:nilnil // a filter for other sessions
		}
		if r, err := s.knownSession(ctx, id); err != nil || r != nil {
			return nil, err // a session that a hook reports is no hosted orchestrator
		}
		all, err := s.hostedOrchestrators(ctx, "", 0) // a replaced one too, however many runs came after it
		if err != nil {
			return nil, err
		}
		for i := range all {
			if all[i].row.SessionID == id {
				return &orchestratorTarget{sessionID: id, project: all[i].project}, nil
			}
		}
		return nil, nil //nolint:nilnil // unknown: the send reports it
	}
	all, err := s.hostedOrchestrators(ctx, project, agentevent.MaxHosted)
	if err != nil {
		return nil, err
	}
	var hits []orchestratorTarget
	for i := range all {
		if o := &all[i]; o.live && (SessionFilter{Machine: in.To.Machine}).matches(&o.row, false) {
			hits = append(hits, orchestratorTarget{sessionID: o.row.SessionID, project: o.project})
		}
	}
	// With a project the orchestrator of it is meant, also between two of its sessions. Without
	// one, or when it is off or runs for another, a session of that name goes first.
	reserved := false
	if project != "" && len(hits) == 0 {
		if reserved, err = s.takesLetters(ctx, project); err != nil {
			return nil, err
		}
		if reserved && strings.TrimSpace(in.To.Machine) != "" {
			return nil, errx.NotFound("the orchestrator of " + project + " has no live session on that machine; " +
				"leave the machine out and the message wakes it. Nothing was sent")
		}
	}
	if project == "" || len(hits) == 0 && !reserved {
		rows, err := s.cfg.Sessions.ListSessions(ctx)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(rows, func(r model.SessionRow) bool { return in.To.matches(&r, false) }) {
			return nil, nil //nolint:nilnil // the filter resolves it
		}
	}
	switch {
	case len(hits) == 1:
		return &hits[0], nil
	case len(hits) > 1:
		return nil, errx.Validation("several orchestrators are live: name the project with task_key or project_key")
	case project == "":
		return nil, nil //nolint:nilnil // no session of that name either
	}
	return &orchestratorTarget{project: project}, nil // none is live: the message wakes it
}

func (s *Server) takesLetters(ctx context.Context, project string) (bool, error) {
	p, err := s.projectByKey(ctx, project)
	if err != nil {
		return false, err
	}
	return s.orchestrators.TakesLetters(ctx, p.ID)
}

// knownSender refuses a from_session_id that is no session of the caller, as a message to a
// session does: the run is told the id outside the quoted data and answers to it, and each
// id has its own send limit.
func (s *Server) knownSender(ctx context.Context, in *SendSessionMessageIn) error {
	if in.FromSessionID == "" {
		return nil
	}
	from, err := s.knownSession(ctx, in.FromSessionID)
	if err != nil {
		return err
	}
	if from == nil {
		return errx.NotFound("from_session_id: iamhero does not know this session; pass your own id as list_sessions shows it, or leave it out. Nothing was sent")
	}
	in.FromSessionID = from.SessionID
	return nil
}

// tellOrchestrator checks a message as one to any session and leaves it for the orchestrator.
func (s *Server) tellOrchestrator(ctx context.Context, in *SendSessionMessageIn, t *taskmodel.Task, to *orchestratorTarget) (*mcp.CallToolResult, SendSessionMessageOut, error) {
	var none SendSessionMessageOut
	if isOrchestrator(ctx) {
		return nil, none, errx.Forbidden("an orchestrator run does not write to an orchestrator; nothing was sent")
	}
	if err := s.knownSender(ctx, in); err != nil {
		return nil, none, err
	}
	p, err := s.projectByKey(ctx, to.project)
	if err != nil {
		return nil, none, err
	}
	in.SessionID = to.sessionID
	if in.SessionID == "" {
		in.SessionID = "orchestrator of " + p.Key
	}
	row := &model.SessionRow{Projects: []model.ProjectRef{{ID: p.ID, Key: p.Key}}, ProjectsKnown: true}
	row.SessionID = in.SessionID
	if err = s.refuseMismatchWith(ctx, row, in, t); err != nil {
		return nil, none, err
	}
	refund, err := s.checkSendLimits(ctx, in.FromSessionID, "orchestrator:"+p.ID.Hex())
	if res, lim, ok := limitedResult(err); ok {
		return res, SendSessionMessageOut{SessionID: in.SessionID, Status: "rate_limited", LimitedOut: lim}, nil
	}
	if err != nil {
		return nil, none, err
	}
	posted, err := s.orchestrators.Tell(ctx, &orchestrator.Letter{ProjectID: p.ID, FromSession: in.FromSessionID, Text: in.Text})
	if err != nil {
		refund() // nothing was queued
		return nil, none, err
	}
	note := "The orchestrator of " + p.Key + " is told of it in a run that starts now, or in the next turn when one is going."
	if posted.Paused {
		note = "The orchestrator of " + p.Key + " is paused: the message waits until the owner resumes it."
	}
	return nil, SendSessionMessageOut{MessageID: posted.ID.Hex(), SessionID: in.SessionID, Status: "queued", Note: note}, nil
}
