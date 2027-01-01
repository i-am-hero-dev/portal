// Package mcpserver — types_highlight.go: get_task returns the passages the
// owner highlighted (HERO-86), so an agent sees what they marked as
// important.
package mcpserver

import (
	"context"
	"time"

	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// HighlightView is one highlighted passage in get_task.
type HighlightView struct {
	ID string `json:"id"`
	// Target is "description" or "attachment:<id>".
	Target string `json:"target"`
	Text   string `json:"text"`
	By     string `json:"by"`
	At     string `json:"at"`
}

// highlightsView lists the task's highlights; a store error is logged and
// leaves the list empty so get_task still answers.
func (s *Server) highlightsView(ctx context.Context, t *taskmodel.Task) []HighlightView {
	if s.cfg.Highlights == nil {
		return nil
	}
	list, err := s.cfg.Highlights.List(ctx, t.ID)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("list highlights", zap.String("task", t.Key), zap.Error(err))
		return nil
	}
	out := make([]HighlightView, 0, len(list))
	for _, h := range list {
		out = append(out, HighlightView{ID: h.ID.Hex(), Target: h.Target, Text: h.Exact, By: h.By, At: h.CreatedAt.UTC().Format(time.RFC3339)})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
