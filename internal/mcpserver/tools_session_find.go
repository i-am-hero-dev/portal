// Package mcpserver — tools_session_find.go: find sessions by machine and
// name, address a message by such a filter, and read a sent message's
// delivery state and answers. Agents used to read the database for this:
// list_sessions gave every session of the week with no way to narrow it,
// and nothing told the sender whether its message arrived.
package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/agentevent/model"
	msgservice "iamhero.dev/internal/agentmsg/service"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// SessionFilter narrows sessions. Both parts match case-insensitively as
// substrings; an empty part matches everything.
type SessionFilter struct {
	Machine string `json:"machine,omitempty" jsonschema:"part of the machine name, e.g. laptop or desk-mac"`
	Query   string `json:"query,omitempty" jsonschema:"part of the session's name, folder, branch, held task key or id"`
}

func (f SessionFilter) empty() bool {
	return strings.TrimSpace(f.Machine) == "" && strings.TrimSpace(f.Query) == ""
}

// matches reports whether the row fits the filter. Closed sessions
// (SessionEnd seen) never match unless withEnded: they cannot answer.
func (f SessionFilter) matches(r *model.SessionRow, withEnded bool) bool {
	if r.Closed && !withEnded {
		return false
	}
	if m := strings.ToLower(strings.TrimSpace(f.Machine)); m != "" && !strings.Contains(strings.ToLower(r.Machine), m) {
		return false
	}
	q := strings.ToLower(strings.TrimSpace(f.Query))
	if q == "" {
		return true
	}
	for _, v := range []string{r.DisplayName(), r.Name, r.Cwd, r.GitBranch, r.TaskKey, r.SessionID} {
		if strings.Contains(strings.ToLower(v), q) {
			return true
		}
	}
	return false
}

// maxCandidatesShown caps the sessions listed in an "ambiguous" error.
const maxCandidatesShown = 8

// resolveSession turns a filter into exactly one open session id. None or
// several is an error naming the candidates, so the agent can narrow the
// filter instead of a message going to the wrong session.
func (s *Server) resolveSession(ctx context.Context, f SessionFilter) (string, error) {
	if f.empty() {
		return "", errx.Validation("give session_id, or to with machine and/or query")
	}
	rows, err := s.cfg.Sessions.ListSessions(ctx)
	if err != nil {
		return "", err
	}
	var hits []*model.SessionRow
	for i := range rows {
		if f.matches(&rows[i], false) {
			hits = append(hits, &rows[i])
		}
	}
	switch len(hits) {
	case 1:
		return hits[0].SessionID, nil
	case 0:
		return "", errx.NotFound(fmt.Sprintf("no open session matches machine=%q query=%q; list_sessions shows them", f.Machine, f.Query))
	}
	lines := make([]string, 0, maxCandidatesShown)
	for i, h := range hits {
		if i == maxCandidatesShown {
			lines = append(lines, fmt.Sprintf("… and %d more", len(hits)-i))
			break
		}
		lines = append(lines, fmt.Sprintf("%s %q on %s", h.SessionID, h.DisplayName(), h.Machine))
	}
	return "", errx.Validation(fmt.Sprintf("%d sessions match; narrow the filter or pass session_id: %s", len(hits), strings.Join(lines, "; ")))
}

// GetSessionMessageIn is the get_session_message input.
type GetSessionMessageIn struct {
	MessageID string `json:"message_id" jsonschema:"the message_id send_session_message returned"`
}

// SessionAnswerView is one answer that came back for a message.
type SessionAnswerView struct {
	MessageID string `json:"message_id"`
	// FromSession is the session that answered.
	FromSession string `json:"from_session"`
	At          string `json:"at"`
	Text        string `json:"text"`
}

// GetSessionMessageOut is where a sent message is and what came back.
type GetSessionMessageOut struct {
	MessageID string `json:"message_id"`
	SessionID string `json:"session_id"`
	State     string `json:"state" jsonschema:"queued (stays so for a message to an orchestrator), leased, delivered, seen, uncertain, or expired (not handed over within an hour; it never will be, send it to another session)"`
	Via       string `json:"via,omitempty" jsonschema:"runner or channel"`
	CreatedAt string `json:"created_at"`
	// DeliveredAt / SeenAt are empty until it happened.
	DeliveredAt string              `json:"delivered_at,omitempty"`
	SeenAt      string              `json:"seen_at,omitempty"`
	Answers     []SessionAnswerView `json:"answers"`
}

func (s *Server) registerSessionFindTools() {
	if s.cfg.SessionMessages == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "get_session_message",
		Description: "Check a message you sent with send_session_message: state (queued, leased, delivered, seen = the session's model has it, uncertain), via (runner/channel), times, " +
			"and the answers that came back to you (only when you sent it with from_session_id). Example: {\"message_id\":\"6b22f5c6240000000000c5a6\"}.",
		Annotations: readOnly,
	}, s.getSessionMessage)
}

func (s *Server) getSessionMessage(ctx context.Context, _ *mcp.CallToolRequest, in GetSessionMessageIn) (*mcp.CallToolResult, GetSessionMessageOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksRead); err != nil {
		return nil, GetSessionMessageOut{}, err
	}
	m, answers, err := s.cfg.SessionMessages.MessageStatus(ctx, in.MessageID)
	if err != nil {
		return nil, GetSessionMessageOut{}, err
	}
	out := GetSessionMessageOut{
		MessageID: m.ID.Hex(), SessionID: m.SessionID, State: msgservice.DeliveryState(m, utc.Now()),
		Via: m.DeliveredVia, CreatedAt: rfc3339(&m.CreatedAt), DeliveredAt: rfc3339(m.DeliveredAt), SeenAt: rfc3339(m.SeenAt),
		Answers: make([]SessionAnswerView, 0, len(answers)),
	}
	for i := range answers {
		a := &answers[i]
		out.Answers = append(out.Answers, SessionAnswerView{MessageID: a.ID.Hex(), FromSession: a.SessionID, At: rfc3339(&a.CreatedAt), Text: a.Text})
	}
	return nil, out, nil
}

func rfc3339(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
