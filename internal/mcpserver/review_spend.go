package mcpserver

import (
	"context"
	"strings"
	"time"

	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/sessionrelay"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// longestReview is how far back a review counts. A verdict may come a day after
// its review was started, and the session did other things in between.
const longestReview = 2 * time.Hour

// countReview puts the time of a finished review on the task's spend, when a
// Codex session gave the verdict. Such a session reads one task after another.
// A Claude Code session often posts what its sub-agent found and meanwhile does
// something else, so its time says nothing about the review. ctx acts as the
// reviewer. The verdict is stored already: a failure is only logged.
func (s *Server) countReview(ctx context.Context, t *taskmodel.Task, from time.Time) {
	_, sid, _ := strings.Cut(actor.FromContext(ctx, "").ID, "#")
	if _, hosted := runnermodel.CommitReviewerRun(sid); hosted {
		return // the run itself is on the task, with its price
	}
	if s.cfg.SessionBinder == nil || !strings.HasPrefix(sid, sessionrelay.CodexPrefix) {
		return
	}
	now := utc.Now()
	b := eventmodel.Binding{TaskID: t.ID, TaskKey: t.Key}
	if err := s.cfg.SessionBinder.AddReviewInterval(ctx, sid, b, reviewFrom(from, now), now); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("review: count its cost", zap.String("task", t.Key), zap.Error(err))
	}
}

// reviewFrom is the moment from which a review that ends now counts.
func reviewFrom(started, now time.Time) time.Time {
	if earliest := now.Add(-longestReview); started.Before(earliest) {
		return earliest
	}
	return started
}
