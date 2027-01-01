package mcpserver

import (
	"context"
	"time"

	"iamhero.dev/internal/task/model"
)

// CheckView is a task that checks the one get_task returned (a link of kind
// checks points from it to that task).
type CheckView struct {
	Key        string `json:"key"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	DueAt      string `json:"due_at,omitempty"`
	DeferUntil string `json:"defer_until,omitempty"`
}

// taskChecks lists the tasks that check t, open ones first.
func (s *Server) taskChecks(ctx context.Context, t *model.Task) ([]CheckView, error) {
	if s.cfg.LinkQueries == nil {
		return nil, nil
	}
	list, err := s.cfg.LinkQueries.ChecksOf(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	out := make([]CheckView, 0, len(list))
	for _, c := range list {
		v := CheckView{Key: c.Key, Title: c.Title, Status: c.Status}
		if c.DueAt != nil {
			v.DueAt = c.DueAt.Format(time.RFC3339)
		}
		if c.DeferUntil != nil {
			v.DeferUntil = c.DeferUntil.Format(time.RFC3339)
		}
		out = append(out, v)
	}
	return out, nil
}
