package service

import (
	"context"
	"errors"
	"time"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/pkg/errx"
)

// findSession loads a session of the caller's tenant; an unknown or
// malformed id is "session not found" (also for another tenant's id).
func (s *Service) findSession(ctx context.Context, id string) (*sessionView, error) {
	if s.cfg.Sessions == nil {
		return nil, errors.New("agentmsg: sessions are not configured")
	}
	if id == "" || len(id) > maxSessionIDLen {
		return nil, errx.Validation("session_id is required")
	}
	sess, err := s.cfg.Sessions.FindSession(ctx, id)
	if errors.Is(err, agentevent.ErrSessionNotFound) {
		return nil, errx.NotFound("session not found")
	}
	if err != nil {
		return nil, err
	}
	return &sessionView{Machine: sess.Machine, Closed: sess.Closed, Live: sess.HasLiveChannel(s.now()), Problem: sess.Undeliverable(s.now()), Seen: sess.ChannelSeenAt, OldProblem: sess.DeliveryProblem}, nil
}

// endedError refuses a message to a session that has ended (SessionEnd).
func endedError(id string) error {
	return errx.Conflict("session " + id + " has ended; nobody would read the message, so it was not sent")
}

// sessionView is the part of a session a message needs: the machine for
// its text, Closed and Live to refuse a receiver nothing delivers to.
type sessionView struct {
	Machine string
	Closed  bool
	Live    bool
	Seen    *time.Time // its channel's last poll
	// OldProblem is the last one stored, also when Problem no longer counts it.
	OldProblem string
	Problem    string // why an open session takes no messages
}
