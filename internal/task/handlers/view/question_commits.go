package view

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// Releases is what a question about commits needs of the release service.
type Releases interface {
	Candidate(ctx context.Context, projectID bson.ObjectID) (*release.State, error)
	Approve(ctx context.Context, projectID bson.ObjectID, sha, reason string) (*releasemodel.Mark, error)
}

// data is the block of the task's questions; the release state is read only
// when an open question has commits. When it cannot be read the questions are
// still shown, without a way to approve.
func (h *QuestionHandler) data(ctx context.Context, t *model.Task) views.QuestionsData {
	d := views.NewQuestionsData(t)
	h.hideMerged(ctx, t, &d)
	h.markBlocked(ctx, t, &d)
	if !slices.ContainsFunc(d.Open, func(q model.Question) bool { return len(q.Commits) > 0 }) {
		return d
	}
	st, err := h.releases.Candidate(ctx, t.ProjectID)
	if err != nil {
		logctx.L(ctx, h.log).Warn("release state for the questions", zap.String("task", t.Key), zap.Error(err))
		return d
	}
	d.Release = st
	return d
}

// approve sets the approvals that the owner's yes to q stands for and says what
// it did. shown are the commits the owner's page offered to approve: when others
// wait by now, nothing is approved. It runs before the answer is stored: a
// failure leaves the question open, and a second try goes on with the commits
// that are not approved yet.
func (h *QuestionHandler) approve(ctx context.Context, t *model.Task, q *model.Question, shown []string) (said string, err error) {
	st, err := h.releases.Candidate(ctx, t.ProjectID)
	if err != nil {
		return "", err
	}
	s, err := sortCommits(st, q.Commits, shown)
	if err != nil {
		return "", err
	}
	var done []string
	for _, sha := range s.pending {
		if _, err = h.releases.Approve(ctx, t.ProjectID, sha, "approved in the answer to "+t.Key+" "+q.ID); err != nil {
			if len(done) == 0 {
				return "", err
			}
			return "", errx.Conflict("the question is still open: " + strings.Join(done, ", ") + " got the approval, " + sha[:8] + " did not. Try again, or withdraw the approval above")
		}
		done = append(done, sha[:8])
	}
	return s.said(done), nil
}

// sorted are the commits of a question by what a yes does with them; pending
// holds full shas, the others the short ones for the comment.
type sorted struct{ pending, before, ready, apart []string }

// sortCommits sorts the commits of a question by their state now. It refuses
// when the yes would approve a commit that was not shown as waiting, or when one
// that was shown needs a decision of its own by now. One that was approved or
// shipped meanwhile is no reason to ask again.
func sortCommits(st *release.State, commits, shown []string) (s sorted, err error) {
	for _, sha := range shown {
		if !slices.Contains(commits, sha) {
			return s, errx.Conflict("nothing was approved: the commits of this question changed. Reload the page and confirm again")
		}
	}
	var changed []string
	for _, sha := range commits {
		seen := slices.Contains(shown, sha)
		switch c := st.Standing(sha); {
		case c == nil: // shipped since the question was asked
		case c.Approved():
			s.before = append(s.before, sha[:8])
		case c.Ready():
			s.ready = append(s.ready, sha[:8])
		case c.Bulk() != seen:
			changed = append(changed, sha[:8])
		case seen:
			s.pending = append(s.pending, sha)
		default:
			s.apart = append(s.apart, sha[:8])
		}
	}
	if len(changed) > 0 {
		return s, errx.Conflict("nothing was approved: the state of " + strings.Join(changed, ", ") + " changed after this page was drawn. Reload the page, look at the commits and confirm again")
	}
	if len(s.pending)+len(s.before)+len(s.ready) == 0 {
		return s, errx.Conflict("nothing was approved: none of these commits waits only for a review now. Press Approve at each commit first, or write your own answer")
	}
	return s, nil
}

// said is the line of the comment; done are the commits approved just now.
func (s *sorted) said(done []string) string {
	var out []string
	for _, l := range []struct {
		text string
		shas []string
	}{
		{"Approved for release: ", append(s.before, done...)},
		{"No approval needed, nothing holds them: ", s.ready},
		{"Not approved, sent back or on hold: ", s.apart},
	} {
		if len(l.shas) > 0 {
			out = append(out, l.text+strings.Join(l.shas, ", ")+".")
		}
	}
	return strings.Join(out, " ")
}

// saysApprove: the owner typed the approval instead of pressing the button.
// Only these exact words count; any other text is an answer that approves nothing.
func saysApprove(answer string, commits int) bool {
	a := strings.TrimRight(strings.ToLower(strings.Join(strings.Fields(answer), " ")), ".!")
	return a == "approve" || a == "approved" || a == "approve all" || a == fmt.Sprintf("approve all %d", commits)
}
