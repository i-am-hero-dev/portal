package service

import (
	"context"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/errx"
)

// MaxAnswersShown caps the answers MessageStatus returns for one message.
const MaxAnswersShown = 10

// MessageStatus returns a direct message of the caller's tenant with the
// answers forwarded for it, so an agent that sent a message can see whether
// it was delivered and read, and what came back, without opening the
// database. Task messages are refused: they are not sent by sessions.
func (s *Service) MessageStatus(ctx context.Context, id string) (msg *agentmsg.Message, answers []agentmsg.Message, err error) {
	oid, err := bson.ObjectIDFromHex(strings.TrimSpace(id))
	if err != nil {
		return nil, nil, errx.Validation("message_id must be the id send_session_message returned")
	}
	m, err := s.cfg.Storage.FindMessage(ctx, oid)
	if err != nil {
		return nil, nil, err
	}
	if m.Barrier || m.SessionID == "" && m.Kind != agentmsg.KindOrchestrator {
		return nil, nil, errx.NotFound("message not found")
	}
	answers, err = s.cfg.Storage.AnswersTo(ctx, m.ID.Hex(), MaxAnswersShown)
	if err != nil {
		return nil, nil, err
	}
	return m, answers, nil
}

// DeliveryState names where a direct message is: queued (waiting), leased
// (a runner is writing it), delivered (handed over), seen (the session's
// model has it), uncertain (the write may or may not have arrived),
// expired (not handed over within agentmsg.DirectTTL, or taken back by its
// sender; it never will be).
func DeliveryState(m *agentmsg.Message, now time.Time) string {
	switch {
	case m.Kind == agentmsg.KindOrchestrator:
		return "queued" // a run of the orchestrator is told of it, nothing marks it read
	case m.SeenAt != nil:
		return "seen"
	case m.UncertainAt != nil:
		return "uncertain"
	case m.DeliveredAt != nil || m.AckAt != nil:
		return "delivered"
	case m.LeaseUntil != nil && m.LeaseUntil.After(now):
		return "leased"
	case m.RecalledAt != nil, now.Sub(m.CreatedAt) >= agentmsg.DirectTTL:
		return "expired"
	}
	return "queued"
}
