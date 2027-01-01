package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// countable refuses an ok that would get no commit, so would count for nothing without a word.
// Call it on the normalized r: a back that is stored as an ok counts as one.
// hosted: the token of the run names its review, which is not looked up.
func (s *Server) countable(ctx context.Context, t *taskmodel.Task, asked *reaction.Request, r *taskmodel.Review, reviewID string, hosted bool) error {
	// Without an id a session is taken for the one that was asked last, also when that is over.
	answers := asked != nil && (asked.Open || strings.TrimSpace(reviewID) != "")
	if s.cfg.Handoffs == nil || answers || hosted || r.Verdict != taskmodel.ReviewOK {
		return nil
	}
	turned := ""
	if r.Turned() {
		turned = "your back is stored as an ok, because " + turnedNote + ", and "
	}
	const stored = ". Nothing was stored"
	if id := strings.TrimSpace(reviewID); id != "" {
		held := t.ReviewHold != nil && t.ReviewHold.ID.Hex() == id
		if held || slices.ContainsFunc(t.StartedReviews, func(r taskmodel.StartedReview) bool { return r.ID.Hex() == id }) {
			return nil
		}
		now := ""
		if h := t.ReviewHold; h.ActiveAt(utc.Now()) {
			now = ". " + h.Holder() + " reviews " + h.ShortSHA() + " as " + h.ID.Hex() + ": use that id only when this is the commit you read, and name it in sha"
		}
		return errx.Validation(turned + "review_id " + id + " is no review of " + t.Key + ": pass the id of the message that asked you for this review" + now + stored)
	}
	needs, err := s.needsCommit(ctx, t)
	if err != nil {
		return fmt.Errorf("whether an ok on %s needs a commit is not known: %w", t.Key, err)
	}
	if !needs {
		return nil
	}
	return errx.Validation(turned + "this ok answers no review, so it names no commit and counts for no pull request of " + t.Key + ": start_review with the sha of the commit to review, read it, and answer with that review_id and sha. The answer to a review that is over needs its review_id. Work without code: its author hands it over again with no_code true, then post this ok again" + stored)
}

// needsCommit: an ok on t has to be about a commit, because its project works through
// pull requests. Work that was handed over as no code has none to name, unless a pull
// request of its own branch is open or merged: one that only names the task does not count.
func (s *Server) needsCommit(ctx context.Context, t *taskmodel.Task) (bool, error) {
	rec, err := s.deliveryOf(ctx, t.ID)
	if err != nil {
		return false, fmt.Errorf("load the delivery record: %w", err)
	}
	if len(rec.OwnPRs())+len(rec.MergedOwnPRs()) > 0 {
		return true, nil
	}
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return false, fmt.Errorf("load the comments: %w", err)
	}
	// Asked first: work without code needs no commit, whatever GitHub would say.
	if handed := taskmodel.NewestHandOver(comments); handed != nil && handed.NoCode {
		return false, nil
	}
	used := len(rec.PRs)+len(rec.Opened) > 0
	if !used && s.pulls != nil {
		if used, err = s.pulls.Used(ctx, t.ProjectID); err != nil {
			return false, fmt.Errorf("whether the project works through pull requests: %w", err)
		}
	}
	return used, nil
}
