package service

import (
	"context"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/room"
	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/errx"
)

// Membership and throttle storage of memStore.
type memberKey struct{ room, session string }

func (m *memStore) SetMembership(_ context.Context, name, session string, joined bool, at time.Time) error {
	if m.members == nil {
		m.members = map[memberKey]model.Membership{}
	}
	m.members[memberKey{name, session}] = model.Membership{Room: name, Session: session, Joined: joined, At: at}
	return nil
}

func (m *memStore) RoomMemberships(_ context.Context, name string) ([]model.Membership, error) {
	var out []model.Membership
	for k, v := range m.members {
		if k.room == name {
			out = append(out, v)
		}
	}
	return out, nil
}

func (m *memStore) SessionMemberships(_ context.Context, session string) ([]model.Membership, error) {
	var out []model.Membership
	for k, v := range m.members {
		if k.session == session {
			out = append(out, v)
		}
	}
	return out, nil
}

func (m *memStore) MarkDelivered(_ context.Context, name string, id bson.ObjectID, session string) error {
	for i := range m.lines {
		if m.lines[i].Room == name && m.lines[i].ID == id {
			m.lines[i].DeliveredTo = append(m.lines[i].DeliveredTo, session)
		}
	}
	return nil
}

func (m *memStore) TakeNotice(_ context.Context, session, name string, now time.Time, window time.Duration) (bool, error) {
	if m.notices == nil {
		m.notices = map[memberKey]time.Time{}
	}
	k := memberKey{name, session}
	if last, ok := m.notices[k]; ok && last.After(now.Add(-window)) {
		return false, nil
	}
	m.notices[k] = now
	return true, nil
}

// fakeActivity answers from fixed hits.
type fakeActivity struct {
	room    map[string][]model.Hit // by room name
	session map[string][]model.Hit // by session id
	since   time.Time              // the window start of the last RoomSessions call
	err     error                  // set: RoomSessions fails, as when the database is down
}

func (f *fakeActivity) RoomSessions(_ context.Context, ref model.Ref, since time.Time) ([]model.Hit, error) {
	f.since = since
	if f.err != nil {
		return nil, f.err
	}
	return f.room[ref.Name], nil
}

func (f *fakeActivity) SessionRooms(_ context.Context, session string, _ time.Time) ([]model.Hit, error) {
	return f.session[session], nil
}

// fakeSessions knows a fixed set of sessions.
type fakeSessions map[string]model.SessionInfo

func (f fakeSessions) Session(_ context.Context, id string) (*model.SessionInfo, error) {
	s, ok := f[id]
	if !ok {
		return nil, errx.NotFound("session not found: " + id)
	}
	return &s, nil
}

func (f fakeSessions) ByID(_ context.Context, ids []string) (map[string]model.SessionInfo, error) {
	out := map[string]model.SessionInfo{}
	for _, id := range ids {
		if s, ok := f[id]; ok {
			out[id] = s
		}
	}
	return out, nil
}

func (f fakeSessions) Recent(context.Context) ([]model.SessionInfo, error) {
	out := make([]model.SessionInfo, 0, len(f))
	for _, s := range f {
		out = append(out, s)
	}
	return out, nil
}

// sent is one notification that reached the notifier.
type sent struct{ session, text, by, room string }

// fakeNotifier records what reached it; a session in fail is refused, as
// when its message cannot be queued.
type fakeNotifier struct {
	got  []sent
	fail map[string]bool
}

func (f *fakeNotifier) NotifyRoom(_ context.Context, session, text, by, name string) error {
	if f.fail[session] {
		return errx.Conflict("cannot queue for " + session)
	}
	f.got = append(f.got, sent{session, text, by, name})
	return nil
}

func (f *fakeNotifier) to(session string) []sent {
	var out []sent
	for _, s := range f.got {
		if s.session == session {
			out = append(out, s)
		}
	}
	return out
}

var _ room.Notifier = (*fakeNotifier)(nil)

func open(id, name string) model.SessionInfo {
	return model.SessionInfo{ID: id, Name: name, Machine: "m-" + id[:1], Open: true}
}

func closedSession(id string) model.SessionInfo {
	s := open(id, "")
	s.Open = false
	return s
}

// idOf builds a session id from a letter: "a" -> "aaaaaaaa-0000".
func idOf(c string) string { return strings.Repeat(c, 8) + "-0000" }

// postAs is a say line from a session.
func postAs(name, text, session string) *room.PostInput {
	return &room.PostInput{Room: name, Text: text, Author: "author " + session[:1], AuthorSession: session}
}
