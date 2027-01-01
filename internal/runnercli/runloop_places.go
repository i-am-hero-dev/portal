package runnercli

import (
	"context"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// oldHubWait is the pause in asking for Codex alone after an older hub sent another run.
const oldHubWait = 10 * time.Minute

func isCodex(r *proto.Run) bool { return r.Mode == model.ModeAuto && r.Pipeline == model.CodexPipeline }

// notTaking says why no request for work goes out now. With "" the request has
// its place, and codexOnly says that only a Codex session may fill it.
func (l *Loop) notTaking() (why string, codexOnly bool) {
	if why = l.full(); why != "" {
		return why, false
	}
	codexOnly, ok := l.keepers.startLease()
	if !ok {
		return "no place is free, or a waiting session takes it for its next message", false
	}
	if codexOnly && l.clock().Before(l.oldHubUntil) {
		l.keepers.endLease()
		return "only places kept for Codex are free, and this hub cannot send Codex sessions alone", false
	}
	return "", codexOnly
}

// takeRun starts the run of a request. An older hub ignores codexOnly: a run with
// no place is neither started nor reported, so the hub queues it again.
func (l *Loop) takeRun(ctx context.Context, r *proto.Run, codexOnly bool) {
	if codexOnly && !isCodex(r) {
		l.oldHubUntil = l.clock().Add(oldHubWait)
		l.Log.Warn("the hub sent a run that has no place: not starting it", zap.String("run", r.ID))
		return
	}
	l.start(ctx, r)
}
