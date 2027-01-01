package service

import (
	"context"
	"slices"
	"sort"

	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/errx"
)

// Members lists the open sessions that listen to a room: the sessions its
// routing and claim data point at in the last 24 hours, plus the ones that
// joined, minus the ones that left. A session that has ended is not a
// member. The room must exist for the caller.
func (s *Service) Members(ctx context.Context, name string) ([]model.Member, error) {
	ref, err := model.ParseRoom(name)
	if err != nil {
		return nil, err
	}
	if err = s.cfg.Resolver.Resolve(ctx, ref); err != nil {
		return nil, err
	}
	return s.roomMembers(ctx, ref)
}

// roomMembers is Members for a room that is already resolved.
func (s *Service) roomMembers(ctx context.Context, ref model.Ref) ([]model.Member, error) {
	var hits []model.Hit
	if s.cfg.Activity != nil {
		var err error
		if hits, err = s.cfg.Activity.RoomSessions(ctx, ref, s.cfg.Clock().Add(-model.MembershipWindow)); err != nil {
			return nil, err
		}
	}
	ms, err := s.cfg.Storage.RoomMemberships(ctx, ref.Name)
	if err != nil {
		return nil, err
	}
	merged := mergeMembers(hits, ms)
	if s.cfg.Sessions == nil {
		return merged, nil
	}
	ids := make([]string, len(merged))
	for i := range merged {
		ids[i] = merged[i].Session
	}
	known, err := s.cfg.Sessions.ByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]model.Member, 0, len(merged))
	for _, m := range merged {
		info, ok := known[m.Session]
		if !ok || !info.Open {
			continue // a session iamhero does not know, or one that ended, is not listening
		}
		m.Name, m.Machine = info.Name, info.Machine
		out = append(out, m)
	}
	return out, nil
}

// mergeMembers combines activity hits with stored joins and leaves: a leave
// removes the session whatever its activity says, a join adds it. The result
// is sorted by session id so listings and tests are stable.
func mergeMembers(hits []model.Hit, ms []model.Membership) []model.Member {
	left := map[string]bool{}
	bySession := map[string]*model.Member{}
	get := func(id string) *model.Member {
		m, ok := bySession[id]
		if !ok {
			m = &model.Member{Session: id}
			bySession[id] = m
		}
		return m
	}
	addWhy := func(m *model.Member, w model.Why) {
		for _, x := range m.Why {
			if x == w {
				return
			}
		}
		m.Why = append(m.Why, w)
	}
	for i := range ms {
		if !ms[i].Joined {
			left[ms[i].Session] = true
			continue
		}
		addWhy(get(ms[i].Session), model.WhyJoined)
	}
	for i := range hits {
		m := get(hits[i].Session)
		addWhy(m, hits[i].Why)
		m.Holds = m.Holds || hits[i].Holds
	}
	out := make([]model.Member, 0, len(bySession))
	for id, m := range bySession {
		if !left[id] {
			out = append(out, *m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Session < out[j].Session })
	return out
}

// Listens reports whether the session takes part in the room.
func (s *Service) Listens(ctx context.Context, name, session string) (bool, error) {
	ref, err := model.ParseRoom(name)
	if err != nil {
		return false, err
	}
	member, left, err := s.memberRooms(ctx, session)
	if err != nil || left[ref.Name] {
		return false, err
	}
	if slices.Contains(member, ref.Name) {
		return true, nil
	}
	posted, err := s.cfg.Storage.PostedRooms(ctx, session)
	return slices.Contains(posted, ref.Name), err
}

// Join makes the session a member of the room. The session must exist.
func (s *Service) Join(ctx context.Context, name, session string) error {
	return s.setMembership(ctx, name, session, true)
}

// Leave removes the session from the room: it no longer counts it in
// room_unread and gets no notifications from it, until it joins again.
func (s *Service) Leave(ctx context.Context, name, session string) error {
	return s.setMembership(ctx, name, session, false)
}

func (s *Service) setMembership(ctx context.Context, name, session string, joined bool) error {
	ref, err := model.ParseRoom(name)
	if err != nil {
		return err
	}
	if session == "" {
		return errx.Validation("session is required")
	}
	if err = s.cfg.Resolver.Resolve(ctx, ref); err != nil {
		return err
	}
	if s.cfg.Sessions != nil {
		if _, err = s.cfg.Sessions.Session(ctx, session); err != nil {
			return err
		}
	}
	return s.cfg.Storage.SetMembership(ctx, ref.Name, session, joined, s.cfg.Clock())
}

// memberRooms lists the rooms the session is a member of and the rooms it
// left, by activity in the last 24 hours and by joins.
func (s *Service) memberRooms(ctx context.Context, session string) (member []string, left map[string]bool, err error) {
	left = map[string]bool{}
	ms, err := s.cfg.Storage.SessionMemberships(ctx, session)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	for i := range ms {
		if !ms[i].Joined {
			left[ms[i].Room] = true
		} else if !seen[ms[i].Room] {
			seen[ms[i].Room] = true
			member = append(member, ms[i].Room)
		}
	}
	if s.cfg.Activity == nil {
		return member, left, nil
	}
	hits, err := s.cfg.Activity.SessionRooms(ctx, session, s.cfg.Clock().Add(-model.MembershipWindow))
	if err != nil {
		return nil, nil, err
	}
	for i := range hits {
		if r := hits[i].Room; !seen[r] && !left[r] {
			seen[r] = true
			member = append(member, r)
		}
	}
	return member, left, nil
}
