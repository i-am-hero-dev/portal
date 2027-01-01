package mcpserver

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
)

// assigneeName is the display name of an assignee for get_task. Without a
// member directory, or for a person who is no longer a member, the id stays
// the only answer and the name is left out.
func (s *Server) assigneeName(ctx context.Context, id string) string {
	if id == "" || s.cfg.People == nil {
		return ""
	}
	list, err := s.cfg.People.Members(ctx)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Debug("assignee name unavailable", zap.String("assigneeID", id), zap.Error(err))
		return ""
	}
	for _, p := range list {
		if p.ID == id {
			return p.Name
		}
	}
	return ""
}
