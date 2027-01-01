package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

const toolRequestWork = "request_work"

// RequestWorkIn is the request_work input.
type RequestWorkIn struct {
	SessionID string `json:"session_id" jsonschema:"your own session id (Claude Code: as in the iamhero messages you get; Codex: codex- and $CODEX_THREAD_ID; Pi: pi- and the session id)"`
	Slots     int    `json:"slots" jsonschema:"how many more tasks you can take now, 1 to 5"`
}

// QueuedRequest is the request in the queue of one project's orchestrator.
type QueuedRequest struct {
	ProjectKey string `json:"project_key"`
	Slots      int    `json:"slots"`
	At         string `json:"at"`
	// Earlier: you asked less than 10 minutes ago and got nothing since; that request stands.
	Earlier bool `json:"earlier,omitempty"`
}

// RequestWorkOut is the request_work result.
type RequestWorkOut struct {
	Queued QueuedRequest `json:"queued"`
	Note   string        `json:"note"`
}

func (s *Server) registerRequestWork() {
	addTool(s.mcp, &mcp.Tool{
		Name: toolRequestWork,
		Description: "Ask the project's orchestrator for work: you can take this many more tasks now, also while the ones you hold only wait (for CI, a measurement, a review). It wakes the orchestrator; the assignment, or why there is none, comes to your session as a message. " +
			"Do not write to the orchestrator to ask for work: this call does that. Example: {\"session_id\":\"<your id>\",\"slots\":1}.",
	}, s.requestWork)
}

func (s *Server) requestWork(ctx context.Context, _ *mcp.CallToolRequest, in RequestWorkIn) (*mcp.CallToolResult, RequestWorkOut, error) {
	var out RequestWorkOut
	if err := requireScope(ctx, model.ScopeTasksWork); err != nil {
		return nil, out, err
	}
	if areascope.From(ctx) != nil {
		return nil, out, errx.Forbidden("nothing was queued: your key is limited to areas, and an orchestrator gives work of its whole project. Take a task yourself: list_tasks with view available and unclaimed true")
	}
	sid, known, err := s.ownSession(ctx, in.SessionID)
	switch {
	case err != nil:
		return nil, out, err
	case sid == "":
		return nil, out, errx.Validation("nothing was queued: pass your own session_id, the work comes there")
	case !known:
		return nil, out, errx.Validation("nothing was queued: iamhero does not know session " + sid + ", no hook or runner has reported it, so no message would reach it. Pass your own session_id")
	}
	if err = s.refuseOtherSession(ctx, sid, "Nothing was queued."); err != nil {
		return nil, out, err
	}
	if err = s.refuseUnreached(ctx, sid); err != nil {
		return nil, out, err
	}
	a, err := s.orchestrators.RequestWork(ctx, sid, in.Slots)
	if err != nil {
		return nil, out, err
	}
	out.Note = "Queued. The assignment, or why there is none, comes as a message to this session: end your turn or go on, do not ask again for 10 minutes and write to no other session."
	out.Queued = QueuedRequest{ProjectKey: a.ProjectKey, Slots: a.Slots, At: rfc3339(&a.At), Earlier: a.Earlier}
	return nil, out, nil
}

// refuseUnreached: the answer to a request is a message, so one from a session that is
// closed or that messages do not reach would never be answered.
func (s *Server) refuseUnreached(ctx context.Context, sessionID string) error {
	r, err := s.knownSession(ctx, sessionID)
	switch {
	case err != nil:
		return err
	case r == nil || r.Closed:
		return errx.Conflict("nothing was queued: session " + sessionID + " is closed. Pass the id of the session you work in")
	}
	now := utc.Now()
	why := r.Undeliverable(now)
	if why == "" && !r.HasLiveChannel(now) {
		why = "nothing brings them to it now"
	}
	if why != "" {
		return errx.Conflict("nothing was queued: messages do not reach session " + sessionID + " (" + why + "), and the work comes as one. Take a task yourself: list_tasks with view available and unclaimed true")
	}
	return nil
}
