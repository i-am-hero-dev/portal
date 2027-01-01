package view

import (
	"context"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/logctx"
)

// commitBase is the commit URL prefix of the project's one GitHub repo, or ""
// when the project has none or several (a code would then link to a guess).
// It reads stored routing rules only; no outside service is called.
func (h *Handler) commitBase(ctx context.Context, projectID string) string {
	if h.repos == nil {
		return ""
	}
	list, err := h.repos.ListRoutes(ctx, projectID)
	if err != nil {
		logctx.L(ctx, h.log).Warn("wal: project repos", zap.String("project", projectID), zap.Error(err))
		return ""
	}
	var found string
	for i := range list.Routes {
		r := &list.Routes[i]
		if r.Kind != model.RouteGitRemote || r.IsPending() {
			continue
		}
		if found != "" {
			return "" // two repos: ambiguous
		}
		found = r.Pattern
	}
	// The pattern is stored as host/owner/repo in lower case.
	if !strings.HasPrefix(found, "github.com/") || strings.Count(found, "/") != 2 {
		return ""
	}
	return "https://" + found + "/commit/"
}
