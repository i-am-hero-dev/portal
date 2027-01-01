package service

import (
	"context"
	"net/http"
	"sort"

	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/errx"
)

// readUnread serves a read with no explicit since. Without a session it is
// the newest lines. With one, it is what the session has not read yet (the
// newest lines the first time), and the session's position moves on.
func (s *Service) readUnread(ctx context.Context, name, session string, limit int) ([]model.Line, error) {
	if session == "" {
		return s.cfg.Storage.Newest(ctx, name, limit)
	}
	cur, err := s.cfg.Storage.Cursor(ctx, session, name)
	var lines []model.Line
	switch {
	case err == nil:
		lines, err = s.cfg.Storage.After(ctx, name, &model.Line{ID: cur.LineID, CreatedAt: cur.LineAt}, limit)
	case isNotFound(err):
		lines, err = s.cfg.Storage.Newest(ctx, name, limit)
	}
	if err != nil || len(lines) == 0 {
		return lines, err
	}
	// If the position cannot be saved the lines are still returned: the
	// worst case is that they come again on the next read.
	if err := s.cfg.Storage.SetCursor(ctx, session, name, &lines[len(lines)-1], s.cfg.Clock()); err != nil {
		return nil, err
	}
	return lines, nil
}

// maxUnreadRooms bounds how many rooms one room_unread call returns. Every
// candidate room is still checked: cutting the candidate list instead would
// hide a room with news for ever once a session had read 100 quiet rooms that
// sort before it. The candidates are bounded by what one session touched in
// its life plus its member rooms of the last 24 hours.
const maxUnreadRooms = 100

// Unread lists the rooms with unread lines for the session: the rooms it
// has read or said something in. A room whose project or task is no longer
// visible is left out. Lines the session wrote itself do not count.
func (s *Service) Unread(ctx context.Context, session string) ([]model.Unread, error) {
	cursors, err := s.cfg.Storage.Cursors(ctx, session)
	if err != nil {
		return nil, err
	}
	byRoom := make(map[string]*model.Cursor, len(cursors))
	rooms := make([]string, 0, len(cursors))
	for i := range cursors {
		byRoom[cursors[i].Room] = &cursors[i]
		rooms = append(rooms, cursors[i].Room)
	}
	posted, err := s.cfg.Storage.PostedRooms(ctx, session)
	if err != nil {
		return nil, err
	}
	for _, r := range posted {
		if _, ok := byRoom[r]; !ok {
			rooms = append(rooms, r)
		}
	}
	// Rooms the session is a member of (activity in the last 24 hours and
	// joins) come on top of the ones it touched; a room it left is dropped
	// everywhere. A member room it never read counts the lines of the last
	// 24 hours, not the whole history.
	member, left, err := s.memberRooms(ctx, session)
	if err != nil {
		return nil, err
	}
	touched := make(map[string]bool, len(rooms))
	for _, r := range rooms {
		touched[r] = true
	}
	memberOnly := map[string]bool{}
	for _, r := range member {
		if !touched[r] {
			memberOnly[r] = true
			rooms = append(rooms, r)
		}
	}
	rooms = dropRooms(rooms, left)
	sort.Strings(rooms)
	out := []model.Unread{}
	for _, r := range rooms {
		if len(out) == maxUnreadRooms {
			break
		}
		ref, err := model.ParseRoom(r)
		if err != nil {
			continue // a stored name that no longer parses is not a room
		}
		if rErr := s.cfg.Resolver.Resolve(ctx, ref); rErr != nil {
			if isNotFound(rErr) {
				continue
			}
			return nil, rErr
		}
		cur := byRoom[r]
		if cur == nil && memberOnly[r] {
			cur = &model.Cursor{LineAt: s.cfg.Clock().Add(-model.MembershipWindow)}
		}
		n, last, err := s.cfg.Storage.CountUnread(ctx, r, session, cur)
		if err != nil {
			return nil, err
		}
		if n > 0 {
			out = append(out, model.Unread{Room: r, Count: n, LastAt: last})
		}
	}
	return out, nil
}

// isNotFound tells a missing cursor or room from a storage failure.
func isNotFound(err error) bool { return errx.HTTPStatus(err) == http.StatusNotFound }

// dropRooms removes the left rooms and repeats from the list.
func dropRooms(rooms []string, left map[string]bool) []string {
	seen := map[string]bool{}
	out := rooms[:0]
	for _, r := range rooms {
		if !left[r] && !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}
