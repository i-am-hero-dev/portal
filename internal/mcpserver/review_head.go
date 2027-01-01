package mcpserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
)

// ReviewPRView is the pull request into the default branch that a review is about.
type ReviewPRView struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	URL    string `json:"url,omitempty"`
}

// namePR takes only a full commit id and ties the review to the task's open pull request when it reads its last
// commit, and refuses one of a commit that the request has moved on from: an ok
// on it would let nothing merge. The record follows events that come late, twice or
// not at all, so GitHub is asked too, and nothing starts while the two disagree.
//
// A review is always about what its commit brings to the default branch, the only one
// that iamhero merges into: the same commit can be the head of another pull request, now
// or later. So one that goes into another branch is not named to the reviewer.
func (s *Server) namePR(ctx context.Context, t *taskmodel.Task, in *task.ReviewStartInput) error {
	// Everything after this, and the review itself, has the full id. The first digits are
	// never made full: another commit can begin the same, and GitHub does not tell.
	sha := strings.ToLower(strings.TrimSpace(in.SHA))
	if !gitsha.Full(sha) {
		return errx.Validation("sha must be the full commit id, 40 hex digits: another commit can begin with the same digits. git rev-parse <sha> prints the full one")
	}
	in.SHA = sha
	if s.cfg.Deliveries == nil {
		return nil
	}
	rec, err := s.cfg.Deliveries.Get(ctx, t.ID)
	if errors.Is(err, delivery.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the delivery record: %w", err)
	}
	pr, passed := rec.PRForReview(sha)
	about := rec.ClosedPRsOf(sha)
	if one := cmp.Or(pr, passed); one != nil {
		about = []*deliverymodel.PR{one}
	}
	for _, p := range about {
		if err = s.cfg.Deliveries.CheckHead(ctx, t.ID, p); err != nil {
			return err
		}
	}
	switch {
	case passed != nil:
		return errx.Conflict(fmt.Sprintf("%s is not the last commit of pull request #%d in %s any more: review %s", sha[:min(8, len(sha))], passed.Number, passed.Repo, passed.HeadSHA))
	case pr != nil && pr.Base == "":
		in.SHA, in.PR = pr.HeadSHA, &taskmodel.ReviewPR{Repo: pr.Repo, Number: pr.Number, URL: pr.URL}
	case pr != nil:
		in.SHA = pr.HeadSHA
	}
	return nil
}

func reviewPRView(p *taskmodel.ReviewPR) *ReviewPRView {
	if p == nil {
		return nil
	}
	return &ReviewPRView{Repo: p.Repo, Number: p.Number, URL: p.URL}
}

// acceptedBy lists the commits that an ok at sha accepts: those of the task's
// open pull request that ends there, else those on the main branch since
// production. doubt says why they are not known.
func (s *Server) acceptedBy(ctx context.Context, t *taskmodel.Task, sha string) (shas []string, doubt string, err error) {
	short := sha[:min(8, len(sha))]
	if s.cfg.Deliveries != nil {
		rec, derr := s.cfg.Deliveries.Get(ctx, t.ID)
		if derr != nil && !errors.Is(derr, delivery.ErrNotFound) {
			return nil, "", fmt.Errorf("load the delivery record: %w", derr)
		}
		if derr == nil {
			if pr, _ := rec.PRForReview(sha); pr != nil {
				all, whole := rec.Trail(pr)
				if !whole {
					return nil, fmt.Sprintf("not all commits of pull request #%d up to %s are known", pr.Number, short), nil
				}
				return all, "", nil
			}
		}
	}
	if s.releases == nil {
		return nil, "the commits of the main branch cannot be read here", nil
	}
	st, err := s.releases.Candidate(ctx, t.ProjectID)
	if err != nil {
		return nil, "", err
	}
	if shas = st.SpeaksFor(t.Key, sha); len(shas) == 0 {
		return nil, "commit " + short + " is not a commit of the task among those read after production", nil
	}
	return shas, "", nil
}

// coversCommit tells whether a verdict at another commit of the task speaks for
// sha as well. What is not known counts as no: a review too many costs less than a
// commit that nobody may review.
func (s *Server) coversCommit(t *taskmodel.Task, sha string) func(context.Context, string) (bool, error) {
	sha = strings.ToLower(strings.TrimSpace(sha))
	return func(ctx context.Context, verdictSHA string) (bool, error) {
		shas, _, err := s.acceptedBy(ctx, t, verdictSHA)
		return slices.ContainsFunc(shas, func(c string) bool { return strings.HasPrefix(c, sha) }), err
	}
}

// lacksReview tells whether the release waits for a review of the commit on this
// task although a verdict at a later commit covers it. That another task of the
// commit waits for its own review is no reason to repeat this one, and neither is
// an ok that only Codex can give when the reviewer is another model.
func (s *Server) lacksReview(t *taskmodel.Task, sha string, codex bool) func(context.Context) (bool, error) {
	standing := s.askStanding(t, sha, func(st *release.Standing) bool { return st.Lacks(t.Key, codex) })
	if !codex {
		return standing
	}
	return func(ctx context.Context) (bool, error) {
		if _, missed, err := s.missedCodex(ctx, t, sha); err != nil || missed {
			return missed, err
		}
		return standing(ctx)
	}
}

// codexNeeded tells whether the release holds the commit and takes only the ok of a
// Codex session for it, because it names no task, or whether the review by Codex that
// the tier asked for got no reviewer: then an ok from before after does not count.
func (s *Server) codexNeeded(t *taskmodel.Task, sha string) func(context.Context) (needed bool, after time.Time, err error) {
	standing := s.askStanding(t, sha, func(st *release.Standing) bool { return st.Block != nil && st.Block.Alone })
	return func(ctx context.Context) (bool, time.Time, error) {
		ended, missed, err := s.missedCodex(ctx, t, sha)
		if err != nil || missed {
			return missed, ended, err
		}
		alone, err := standing(ctx)
		return alone, time.Time{}, err
	}
}

// missedCodex tells whether the merge or the close needs the ok of Codex on the commit
// because the review asked for it was given up, and when that was. It does not say whether
// an ok came since.
func (s *Server) missedCodex(ctx context.Context, t *taskmodel.Task, sha string) (ended time.Time, missed bool, err error) {
	if s.cfg.Reactions == nil {
		return ended, false, nil
	}
	rs, err := s.cfg.Reactions.ByTask(ctx, t.ID)
	if err != nil {
		return ended, false, fmt.Errorf("load the automatic reviews: %w", err)
	}
	var rec *deliverymodel.Delivery
	if s.cfg.Deliveries != nil {
		if rec, err = s.cfg.Deliveries.Get(ctx, t.ID); err != nil && !errors.Is(err, delivery.ErrNotFound) {
			return ended, false, fmt.Errorf("load the delivery record: %w", err)
		}
	}
	ended, missed = reaction.LacksCodex(rs, rec, sha)
	return ended, missed, nil
}

// askStanding asks how the commit stands in the release; no when it is not after
// production.
func (s *Server) askStanding(t *taskmodel.Task, sha string, is func(*release.Standing) bool) func(context.Context) (bool, error) {
	sha = strings.ToLower(strings.TrimSpace(sha))
	return func(ctx context.Context) (bool, error) {
		if s.releases == nil {
			return false, nil
		}
		st, err := s.releases.Candidate(ctx, t.ProjectID)
		if err != nil {
			return false, err
		}
		for i := range st.Standings {
			if strings.HasPrefix(st.Standings[i].Commit.SHA, sha) {
				return is(&st.Standings[i]), nil
			}
		}
		return false, nil
	}
}
