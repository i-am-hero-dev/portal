package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

var _ task.ReleaseNotices = (*Service)(nil)

// ClaimReleased implements task.ReleaseNotices. The message is for the session and names no
// task in its fields: one of the task goes to whoever holds it when it is read. It needs no
// live channel, like a room notification. The storage takes the same id once.
func (s *Service) ClaimReleased(ctx context.Context, id bson.ObjectID, sessionID, text string) error {
	now, tenantID := s.now(), tenant.Get(ctx)
	return s.cfg.Storage.Insert(ctx, &agentmsg.Message{
		ID: id, TenantID: tenantID, SessionID: sessionID,
		Kind: agentmsg.KindDirect, Text: text, By: byName(actor.FromContext(ctx, tenantID)),
		CreatedAt: now, ExpireAt: now.Add(agentmsg.Retention),
	})
}
