package service

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/errx"
)

const (
	// rateHours is how many full hours before the present one the rate of
	// spending is read from.
	rateHours = 2
	// minRateSpan keeps one expensive minute after midnight from looking like a
	// rate.
	minRateSpan = 30 * time.Minute
	// noticeRetry is when a notice that was not sent is tried again.
	noticeRetry = time.Minute
	// noticeTime bounds one try and noticesTime all of a look, so that it has the
	// time to hand them on and to start a run.
	noticeTime  = 5 * time.Second
	noticesTime = 20 * time.Second
	// noticeFresh is how old a forecast may be to be told as the present one.
	noticeFresh = 10 * time.Minute
)

// rateFrom is the moment from which spending counts as recent.
func rateFrom(now time.Time) time.Time {
	from := now.UTC().Truncate(time.Hour).Add(-rateHours * time.Hour)
	if day := dayStart(now); from.Before(day) {
		return day
	}
	return from
}

// MayReview returns nil when a hosted review of the project may start now, or
// the error that says why not. Only a limit of its own stops the reviews.
func (s *Service) MayReview(ctx context.Context, projectID bson.ObjectID) error {
	set, err := s.cfg.Store.Get(ctx, projectID)
	if err != nil {
		return err
	}
	if !set.On || set.ReviewUSD == nil {
		return nil
	}
	st, err := s.State(ctx, projectID)
	if err != nil {
		return err
	}
	pending := s.tellOrLook(ctx, st)
	b := st.ReviewBudget()
	if b == nil || !b.Used() {
		return nil
	}
	told := "The owner was told"
	if pending {
		told = "The note for the owner is not confirmed yet, iamhero looks again by itself"
	}
	return errx.Conflict(fmt.Sprintf("reviews stopped: %.2f of %.2f USD for the hosted reviews of today are spent, none starts before 00:00 UTC. %s. An open session can review: give its session_id", b.Spent.USD, b.LimitUSD, told))
}

// tellOrLook is for whoever asks to start something: nobody may ask again today, so
// a notice that could not be written goes to the workflow of the project, which
// keeps it until it is.
func (s *Service) tellOrLook(ctx context.Context, st *orchestrator.State) (pending bool) {
	unsent := s.tell(ctx, st, dueNotices(st))
	if len(unsent) > 0 {
		s.nudge(ctx, st.Settings.ProjectID, unsent)
	}
	return len(unsent) > 0
}

// tellAgain lists the notices about the budgets that next changes: another limit
// may be reached today as well.
func tellAgain(old, next *model.Settings) []model.Notice {
	var out []model.Notice
	own := (old.ReviewUSD == nil) != (next.ReviewUSD == nil)
	if own || old.DailyUSD != next.DailyUSD {
		out = append(out, model.NoticeNear, model.NoticeStopped)
	}
	if own || old.ReviewUSD != nil && *old.ReviewUSD != *next.ReviewUSD {
		out = append(out, model.NoticeReviewsNear, model.NoticeReviewsStopped)
	}
	return out
}
