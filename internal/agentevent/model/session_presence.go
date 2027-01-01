package model

import "time"

// GoneSince is the last sign of life of a session that shows none any more, zero while it
// lives: the runner reports its process, or its hook did in the last ActiveWindow.
func (s *Session) GoneSince(now time.Time) time.Time {
	if s.HasLiveChannel(now) || !s.Closed && now.Sub(s.LastEventAt) < ActiveWindow {
		return time.Time{}
	}
	if s.ChannelSeenAt != nil && s.ChannelSeenAt.After(s.LastEventAt) {
		return *s.ChannelSeenAt
	}
	return s.LastEventAt
}
