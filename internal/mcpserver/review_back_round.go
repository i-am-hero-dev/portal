package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// backRound is the number that a review of the commit sha would have among the reviews of
// the task: from the second on, a should sends nothing back. A review of a main commit for
// the release is no round of the task: what is likely now holds the release each time.
func (s *Server) backRound(ctx context.Context, t *taskmodel.Task, asked *reaction.Request, reviewID, sha string,
	comments []*taskmodel.Comment,
) (int, error) {
	round, err := reaction.RoundOf(ctx, s.cfg.Reactions, t.ID, comments, taskmodel.FilingID(ctx).Hex(), strings.TrimSpace(reviewID))
	if err != nil || round < taskmodel.BlockerFromRound {
		return round, err
	}
	release, err := s.forRelease(ctx, t, asked, strings.TrimSpace(reviewID), sha)
	if release {
		round = 1
	}
	return round, err
}

func (s *Server) forRelease(ctx context.Context, t *taskmodel.Task, asked *reaction.Request, id, sha string) (bool, error) {
	if asked != nil && asked.Record.ForRelease {
		return true, nil
	}
	if h := t.ReviewHold; h != nil && h.CommitOnly && h.ID.Hex() == id {
		return true, nil
	}
	if slices.ContainsFunc(t.StartedReviews, func(r taskmodel.StartedReview) bool { return r.CommitOnly && r.ID.Hex() == id }) {
		return true, nil
	}
	if sha == "" {
		return false, nil
	}
	of, err := s.whose(ctx, t, sha)
	return err == nil && !of.own && of.onMain, err
}

// Compare the original submission before round rules move points or filing adds links.
func submission(in *ReviewIn) string {
	v := *in
	v.SessionID, v.ReviewID, v.TaskKey, v.SHA, v.Code = "", "", "", "", ""
	data, _ := json.Marshal(v) //nolint:errcheck // ReviewIn contains only JSON input types.
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// prepareReview gives the stored comment of a repeated submission, else it judges r.
func (s *Server) prepareReview(ctx context.Context, t *taskmodel.Task, r *taskmodel.Review,
	asked *reaction.Request, reviewID, sha string,
) (*taskmodel.Comment, error) {
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return nil, fmt.Errorf("read the reviews of %s: %w", t.Key, err)
	}
	if !taskmodel.FilingID(ctx).IsZero() {
		for _, c := range comments {
			if c.ID == taskmodel.FilingID(ctx) {
				return s.resumeSubmission(ctx, t, r, comments)
			}
		}
	}
	if r.Round, err = s.backRound(ctx, t, asked, reviewID, sha, comments); err != nil {
		return nil, err
	}
	if err = r.CheckShoulds(); err != nil {
		return nil, errx.Validation(err.Error())
	}
	// Before okStands, which would make follow-ups of a back that is none.
	if err = r.Normalize(); err != nil {
		return nil, errx.Validation(err.Error())
	}
	return nil, nil
}

func (s *Server) resumeSubmission(ctx context.Context, t *taskmodel.Task, r *taskmodel.Review, comments []*taskmodel.Comment) (*taskmodel.Comment, error) {
	author := actor.FromContext(ctx, tenant.Get(ctx)).ID
	for _, c := range comments {
		if c.ID != taskmodel.FilingID(ctx) || c.TaskID != t.ID || c.Type != taskmodel.CommentReview || c.Review == nil {
			continue
		}
		same, err := s.sameSession(ctx)
		if err != nil {
			return nil, err
		}
		key, _, _ := strings.Cut(author, "#")
		if author == "" || c.AuthorID == "" || !(same(c.AuthorID, author) || c.AuthorID == key) {
			return nil, errx.Conflict("another reviewer has a stored verdict. Pass the same session_id or use end_review and start_review")
		}
		if r.Submission == "" || c.Review.Submission != r.Submission {
			return nil, errx.Conflict("stored verdict is " + c.Review.Verdict + ". This submission differs. Repeat the original or use end_review and start_review")
		}
		*r = *c.Review
		return c, nil
	}
	return nil, errx.Conflict("the stored review comment is unavailable. Use end_review and start_review with your session_id")
}

// A retry cannot change who signed an existing ok.
func storedIdentity(c *taskmodel.Comment, unknown string) error {
	if c.Review == nil || c.Review.Verdict != taskmodel.ReviewOK || c.Review.ReviewerUnknown == (unknown != "") {
		return nil
	}
	const retry = "Pass the original session_id or use end_review and start_review with a known session_id"
	if c.Review.ReviewerUnknown {
		return errx.Conflict("the stored ok does not count because the reviewer was unknown. Use end_review and start_review, then post with a known session_id")
	}
	return errx.Conflict("the reviewer is now unknown. " + retry)
}
