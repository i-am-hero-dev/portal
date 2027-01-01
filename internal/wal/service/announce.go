package service

import (
	"context"

	"go.uber.org/zap"

	evmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/wal/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// announce tells the live stream that a project's WAL got an entry. The event
// carries only the project key, never the text: an open page re-fetches its
// own rendered feed, so tenant scope and escaping stay where they are. A
// failed publish is only logged, the entry is already stored and a page that
// missed the push catches up on its next refresh.
func (s *Service) announce(ctx context.Context, e *model.Entry) {
	if s.cfg.Publisher == nil {
		return
	}
	evt, err := evmodel.NewEvent(live.WALEntryTopic, tenant.Get(ctx), "wal-service", map[string]string{"project": e.ProjectKey})
	if err == nil {
		err = s.cfg.Publisher.Publish(ctx, evt)
	}
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("wal: could not announce an entry", zap.String("project", e.ProjectKey), zap.Error(err))
	}
}
