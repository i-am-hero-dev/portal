package model

import "time"

// Notice is what the owner is told of a day budget, once a day each. The value
// is the field of the settings that keeps the day.
type Notice string

// Notices.
const (
	NoticeNear           Notice = "warnedDay"
	NoticeStopped        Notice = "toldDay"
	NoticeReviewsNear    Notice = "reviewsWarnedDay"
	NoticeReviewsStopped Notice = "reviewsToldDay"
)

// Told is the UTC day (2006-01-02) the owner was told of it last.
func (s *Settings) Told(n Notice) string {
	switch n {
	case NoticeNear:
		return s.WarnedDay
	case NoticeStopped:
		return s.ToldDay
	case NoticeReviewsNear:
		return s.ReviewsWarnedDay
	case NoticeReviewsStopped:
		return s.ReviewsToldDay
	}
	return ""
}

// Since is when the limit that the notice is about was set, zero for one from
// before iamhero kept that.
func (s *Settings) Since(n Notice) time.Time { return s.LimitSince[n] }

// NoticeDay is the UTC day that a notice of this moment is about.
func NoticeDay(at time.Time) string { return at.UTC().Format(time.DateOnly) }
