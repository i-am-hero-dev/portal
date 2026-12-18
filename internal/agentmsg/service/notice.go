package service

import (
	"context"
	"strings"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// NotifyRoom queues a room notification for one session: a short line that
// says a room has news (or, for an owner line, the owner's full text). It
// goes through the same queue as every direct message, so the runner relay
// delivers it after the session's current turn, never as a steer. The
// message has no sender session and carries the room name, so an answer to
// it stays with the owner (see notAnswerable). Like insertDM it needs no
// live channel: the text waits until the relay can reach the session.
func (s *Service) NotifyRoom(ctx context.Context, sessionID, text, by, roomName string) error {
	text, roomName = strings.TrimSpace(text), strings.TrimSpace(roomName)
	switch {
	case roomName == "":
		return errx.Validation("room is required")
	case text == "":
		return errx.Validation("text is required")
	case utf8.RuneCountInString(text) > agentmsg.MaxDirectText:
		return errx.Validation("text is longer than 4000 characters")
	}
	sessionID = strings.TrimSpace(sessionID)
	if _, err := s.findSession(ctx, sessionID); err != nil {
		return err
	}
	now := s.now()
	m := &agentmsg.Message{
		ID: bson.NewObjectID(), TenantID: tenant.Get(ctx), SessionID: sessionID, Room: roomName,
		Kind: agentmsg.KindDirect, Text: text, By: by,
		CreatedAt: now, ExpireAt: now.Add(agentmsg.Retention),
	}
	return s.cfg.Storage.Insert(ctx, m)
}
