package service

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.uber.org/zap"

	"iamhero.dev/internal/room"
	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/logctx"
)

// Why a session is told about a line. A mention wins over a request when
// both apply, since it names the session.
const (
	noticeMention = iota + 1
	noticeRequest
)

// maxNoticeAuthor bounds the author label inside a notification.
const maxNoticeAuthor = 60

// notifyPost tells the sessions that need to know about a posted line. The
// line is stored already, so a failure here is logged and never fails the
// post: the room is still readable with room_read.
//
// A session is told when it is mentioned (@<session id prefix>) or when the
// line is a request in the room of a task it holds. The author is never
// told about its own line, and a room tells a session at most once per
// NoticeWindow, whatever the reason. The text of the line is not part of
// the notification: the session reads the room when it is free.
func (s *Service) notifyPost(ctx context.Context, l *model.Line, ref model.Ref) {
	if s.cfg.Notifier == nil || s.cfg.Sessions == nil {
		return
	}
	targets := map[string]int{}
	s.mentioned(ctx, l, targets)
	if l.Kind == model.KindRequest && ref.IsTask && s.cfg.Activity != nil {
		holders, err := s.cfg.Activity.RoomSessions(ctx, ref, s.cfg.Clock().Add(-model.MembershipWindow))
		if err != nil {
			logctx.L(ctx, s.log()).Warn("room notify: find holders", zap.String("room", l.Room), zap.Error(err))
		}
		for i := range holders {
			if holders[i].Holds && targets[holders[i].Session] == 0 {
				targets[holders[i].Session] = noticeRequest
			}
		}
	}
	author := cleanLabel(l.Author)
	for id, why := range targets {
		if id == l.AuthorSession {
			continue
		}
		text := fmt.Sprintf("you were mentioned in #%s (by %s); read it with room_read when you are free", l.Room, author)
		if why == noticeRequest {
			text = fmt.Sprintf("a request was posted in #%s (by %s), the room of a task you hold; read it with room_read when you are free", l.Room, author)
		}
		s.notify(ctx, id, l.Room, text, true)
	}
}

// mentioned adds the open sessions that the line's @<prefix> mentions name.
// A prefix that matches no session, or more than one, names nobody.
func (s *Service) mentioned(ctx context.Context, l *model.Line, targets map[string]int) {
	prefixes := model.Mentions(l.Text)
	if len(prefixes) == 0 {
		return
	}
	recent, err := s.cfg.Sessions.Recent(ctx)
	if err != nil {
		logctx.L(ctx, s.log()).Warn("room notify: list sessions", zap.String("room", l.Room), zap.Error(err))
		return
	}
	for _, p := range prefixes {
		var hit *model.SessionInfo
		n := 0
		for i := range recent {
			if strings.HasPrefix(strings.ToLower(recent[i].ID), p) {
				hit, n = &recent[i], n+1
			}
		}
		if n == 1 && hit.Open {
			targets[hit.ID] = noticeMention
		}
	}
}

// notify queues one notification, unless the session was told by this room
// within NoticeWindow (throttled) or has ended. An owner line is delivered
// without the throttle.
func (s *Service) notify(ctx context.Context, session, roomName, text string, throttle bool) {
	info, err := s.cfg.Sessions.Session(ctx, session)
	if err != nil || !info.Open {
		return
	}
	if throttle {
		ok, err := s.cfg.Storage.TakeNotice(ctx, session, roomName, s.cfg.Clock(), room.NoticeWindow)
		if err != nil {
			logctx.L(ctx, s.log()).Warn("room notify: throttle", zap.String("room", roomName), zap.Error(err))
			return
		}
		if !ok {
			return
		}
	}
	if err := s.cfg.Notifier.NotifyRoom(ctx, session, text, "room #"+roomName, roomName); err != nil {
		logctx.L(ctx, s.log()).Warn("room notify: deliver", zap.String("room", roomName), zap.String("session", session), zap.Error(err))
	}
}

// cleanLabel folds whitespace and bounds an author label for one line of
// text.
func cleanLabel(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > maxNoticeAuthor {
		s = string([]rune(s)[:maxNoticeAuthor]) + "..."
	}
	return s
}

func (s *Service) log() *zap.Logger { return s.cfg.Logger }
