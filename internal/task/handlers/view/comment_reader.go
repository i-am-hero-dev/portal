package view

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// WithAuthorNames names the other people of a shared space on their comments, status
// changes and claims; without it they are "another member".
func WithAuthorNames(n task.Names) CommentOption {
	return func(h *CommentHandler) { h.names = n }
}

// WithNames names the other people of a shared space in the History tab and on the
// subtask rows; without it they are "another member".
func (h *Handler) WithNames(n task.Names) *Handler {
	h.names = n
	return h
}

func (h *CommentHandler) readerOf(ctx context.Context, people []string) views.Reader {
	return readerOf(ctx, h.names, h.log, people)
}

// readerOf says who looks at the page, with the names of the others among people, all in
// one read. With nobody else nothing is read. A failed read costs only the names.
func readerOf(ctx context.Context, names task.Names, log *zap.Logger, people []string) views.Reader {
	r := views.Reader{ID: actor.OwnerOr(ctx, tenant.Get(ctx))}
	others := views.Others(r.ID, people)
	if names == nil || len(others) == 0 {
		return r
	}
	var err error
	if r.Names, err = names.DisplayNames(ctx, others); err != nil {
		logctx.L(ctx, log).Warn("names of the people on the task page", zap.Error(err))
	}
	return r
}
