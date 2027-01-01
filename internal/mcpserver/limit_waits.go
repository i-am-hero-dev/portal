package mcpserver

import (
	"context"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// LimitWaitView is an agent that waits for the reset of the usage limit of its
// login. It goes on by itself.
type LimitWaitView struct {
	TaskKey   string `json:"task_key"`
	SessionID string `json:"session_id,omitempty"`
	Machine   string `json:"machine,omitempty"`
	State     string `json:"state" jsonschema:"until when it waits; it goes on by itself, so give it no new work and ask nobody"`
}

// LimitWaits lists the agents of the tenant that wait for a usage limit.
type LimitWaits interface {
	LimitWaits(ctx context.Context) ([]LimitWaitView, error)
}

// limitWaits is empty when the server cannot tell.
func (s *Server) limitWaits(ctx context.Context) []LimitWaitView {
	src, ok := s.cfg.Runs.(LimitWaits)
	if !ok {
		return nil
	}
	list, err := src.LimitWaits(ctx)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("list the sessions at a usage limit", zap.Error(err))
	}
	return list
}

// refuseAtLimit: a session that waits for a usage limit gets no new work.
func (s *Server) refuseAtLimit(ctx context.Context, sessionID string) error {
	if state := s.limitState(ctx, sessionID); state != "" {
		return errx.Conflict("this session is " + state + " and then goes on with its own work: give the task to another session, or wait")
	}
	return nil
}

// limitState says for which usage limit the session waits, "" for none.
func (s *Server) limitState(ctx context.Context, sessionID string) string {
	for _, w := range s.limitWaits(ctx) {
		if w.SessionID == sessionID {
			return w.State
		}
	}
	return ""
}

// limitWaitsOf keeps those of one project, or of all that the caller can see.
func (s *Server) limitWaitsOf(ctx context.Context, projectKey string) ([]LimitWaitView, error) {
	all := s.limitWaits(ctx)
	if len(all) == 0 {
		return nil, nil
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, err
	}
	var out []LimitWaitView
	for _, w := range all {
		p := idx.byKey(projectKeyOf(w.TaskKey))
		if p != nil && (projectKey == "" || strings.EqualFold(p.Key, projectKey)) {
			out = append(out, w)
		}
	}
	return out, nil
}
