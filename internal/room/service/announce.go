package service

import (
	"context"

	"go.uber.org/zap"

	evmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// announce tells the live stream that a room got a line. The event carries
// only the room name, never the text: an open page re-fetches its own
// rendered panel, so tenant scope and escaping stay where they are. A failed
// publish is only logged, the line is already stored and a page that missed
// the push catches up on its next refresh.
func (s *Service) announce(ctx context.Context, l *model.Line) {
	if s.cfg.Publisher == nil {
		return
	}
	evt, err := evmodel.NewEvent(live.RoomLineTopic, tenant.Get(ctx), "room-service", map[string]string{"room": l.Room})
	if err == nil {
		err = s.cfg.Publisher.Publish(ctx, evt)
	}
	if err != nil {
		logctx.L(ctx, s.log()).Warn("room: could not announce a line", zap.String("room", l.Room), zap.Error(err))
	}
}
