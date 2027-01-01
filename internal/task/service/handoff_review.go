package service

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// StartReview implements task.Handoffs. One review per task, whichever commit
// it reads: while a round is going on, a second reviewer waits for its
// verdict even when a newer commit is out. A closed task may be reviewed: its
// commit on the main branch holds the release until somebody has read it.
// A commit that has its verdict is refused, see notReviewedYet.
func (s *HandoffService) StartReview(ctx context.Context, taskID string, in *task.ReviewStartInput) (*model.ReviewHold, error) {
	r := &model.ReviewHold{
		ID: bson.NewObjectID(), SHA: strings.ToLower(strings.TrimSpace(in.SHA)), Reviewer: strings.TrimSpace(in.Reviewer),
		Model: strings.TrimSpace(in.Model), SessionID: strings.TrimSpace(in.SessionID), PR: in.PR, CommitOnly: in.CommitOnly, Report: in.Report, Again: strings.TrimSpace(in.Again),
	}
	if !in.ID.IsZero() {
		r.ID = in.ID
	}
	ttl, err := handoffTTL(in.TTL, defaultReviewTTL)
	switch {
	case err != nil:
		return nil, err
	case !gitsha.Full(r.SHA) && (r.Report.IsZero() || r.SHA != ""):
		return nil, task.ErrHandoffSHA
	case r.Reviewer == "" || utf8.RuneCountInString(r.Reviewer) > model.MaxHandoffName:
		return nil, task.ErrHandoffReviewer
	case utf8.RuneCountInString(r.Model) > model.MaxHandoffName:
		return nil, task.ErrHandoffText
	case utf8.RuneCountInString(r.Again) > model.MaxHandoffNote:
		return nil, task.ErrReviewReason
	}
	t, err := s.find(ctx, taskID)
	if err != nil {
		return nil, err
	}
	who, now := actor.FromContext(ctx, tenant.MustGet(ctx)), utc.Now()
	// Before the verdicts are read: one that ends this review now would be missed.
	if t.ReviewHold.ActiveAt(now) {
		return nil, reviewGoesOn(t.ReviewHold)
	}
	if !r.Report.IsZero() && verdictOf(t.VerdictCommit) != verdictOf(in.Seen) {
		return nil, task.ErrHandoffChanged
	}
	if r.Report.IsZero() { // the caller checked that no verdict answers the report
		if err = s.notReviewedYet(ctx, t, in, r.SHA); err != nil {
			return nil, err
		}
	}
	r.ByID, r.ByName, r.StartedAt, r.ExpiresAt = who.ID, who.Name, now, now.Add(ttl)
	ok, err := s.storage.SetReviewHold(ctx, t.ID, r, t.VerdictCommit, now)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, s.whyNoReview(ctx, t.ID, now)
	}
	s.changed(ctx, t.ID, "review started")
	return r, nil
}

// whyNoReview names what refused a review.
func (s *HandoffService) whyNoReview(ctx context.Context, id bson.ObjectID, now time.Time) error {
	t, err := s.storage.FindByID(ctx, id)
	switch {
	case err != nil:
		return err
	case t.ReviewHold.ActiveAt(now):
		return reviewGoesOn(t.ReviewHold)
	}
	return task.ErrHandoffChanged
}

func reviewGoesOn(h *model.ReviewHold) error {
	return task.ErrReviewInProgress.Wrap(fmt.Errorf("%s reads %s since %s UTC, until %s UTC",
		h.Holder(), h.ShortSHA(), hourMinute(h.StartedAt), hourMinute(h.ExpiresAt)))
}

// EndReview implements task.Handoffs.
func (s *HandoffService) EndReview(ctx context.Context, taskID, reviewID string) error {
	return s.finishReview(ctx, taskID, reviewID, bson.NilObjectID)
}

// AnswerReview implements task.Handoffs.
func (s *HandoffService) AnswerReview(ctx context.Context, taskID, reviewID string, verdict bson.ObjectID) error {
	return s.finishReview(ctx, taskID, reviewID, verdict)
}

func (s *HandoffService) finishReview(ctx context.Context, taskID, reviewID string, verdict bson.ObjectID) error {
	t, err := s.find(ctx, taskID)
	if err != nil {
		return err
	}
	if t.ReviewHold == nil {
		return task.ErrReviewNotCurrent
	}
	if t.ReviewHold.ID.Hex() != strings.TrimSpace(reviewID) {
		return task.ErrReviewNotCurrent.Wrap(fmt.Errorf("the current one is %s: %s reads %s",
			t.ReviewHold.ID.Hex(), t.ReviewHold.Holder(), t.ReviewHold.ShortSHA()))
	}
	var by *model.VerdictCommit
	if !verdict.IsZero() {
		by = &model.VerdictCommit{ReviewID: t.ReviewHold.ID, CommentID: verdict, SHA: t.ReviewHold.SHA}
	}
	ok, err := s.storage.ClearReviewHold(ctx, t.ID, t.ReviewHold.ID, by)
	if err != nil {
		return err
	}
	if !ok {
		return task.ErrReviewNotCurrent
	}
	s.changed(ctx, t.ID, "review ended")
	return nil
}

// InFlight implements task.Handoffs.
func (s *HandoffService) InFlight(ctx context.Context, projectID string) ([]*model.Task, error) {
	if projectID == "" {
		return s.storage.FindInFlight(ctx, nil, utc.Now(), task.MaxInFlight)
	}
	oid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return nil, fmt.Errorf("project id: %w", err)
	}
	return s.storage.FindInFlight(ctx, &oid, utc.Now(), task.MaxInFlight)
}

// MarkRecalled implements task.Handoffs.
func (s *HandoffService) MarkRecalled(ctx context.Context, taskID, id bson.ObjectID) error {
	return s.storage.MarkRecalled(ctx, taskID, id)
}

// Ended implements task.Handoffs.
func (s *HandoffService) Ended(ctx context.Context, projectID string) ([]*model.Task, error) {
	var project *bson.ObjectID
	if projectID != "" {
		oid, err := bson.ObjectIDFromHex(projectID)
		if err != nil {
			return nil, fmt.Errorf("project id: %w", err)
		}
		project = &oid
	}
	now := utc.Now()
	since := now.Add(-model.EndListedFor)
	found, err := s.storage.FindEnded(ctx, project, since, now, task.MaxInFlight)
	if err != nil {
		return nil, err
	}
	// Found by one end, listed by the newest one.
	return slices.DeleteFunc(found, func(t *model.Task) bool {
		end := t.NewestEnd(now)
		return end == nil || !end.EndedAt.After(since)
	}), nil
}

// Held implements task.Handoffs.
func (s *HandoffService) Held(ctx context.Context, projectID string) ([]*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return nil, fmt.Errorf("project id: %w", err)
	}
	out, err := s.storage.FindInFlight(ctx, &oid, utc.Now(), task.MaxInFlight)
	if err != nil {
		return nil, err
	}
	claimed, err := s.storage.FindClaimed(ctx, oid, utc.Now(), task.MaxInFlight)
	if err != nil {
		return nil, err
	}
	for _, t := range claimed {
		if !slices.ContainsFunc(out, func(o *model.Task) bool { return o.ID == t.ID }) {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b *model.Task) int { return bytes.Compare(a.ID[:], b.ID[:]) })
	return out[:min(len(out), task.MaxInFlight)], nil
}

// verdictOf is the review that gave the verdict, zero without one.
func verdictOf(v *model.VerdictCommit) bson.ObjectID {
	if v == nil {
		return bson.NilObjectID
	}
	return v.ReviewID
}
