package web

import (
	"context"
	"slices"

	"go.uber.org/zap"

	"iamhero.dev/internal/apps/assets/layouts"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/logctx"
)

// withQuestions puts "questions" right after inbox in the views list, with
// the count of questions agents are waiting on: like the inbox it is
// something only the owner can clear. A failed count drops the badge, not
// the sidebar.
func (h *Handler) withQuestions(ctx context.Context, main []layouts.NavLink) []layouts.NavLink {
	desk, ok := h.tasks.(task.QuestionDesk)
	if !ok {
		return main
	}
	n, err := desk.CountOpenQuestions(ctx)
	if err != nil {
		logctx.L(ctx, h.log).Warn("count open questions", zap.Error(err))
		n = 0
	}
	link := layouts.NavLink{Href: "/all?questions=open", Label: "questions", CountKey: "questions", KeySlot: true, Count: n, Alert: n > 0}
	if len(main) == 0 {
		return append(main, link)
	}
	return slices.Insert(main, 1, link)
}
