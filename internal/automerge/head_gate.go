package automerge

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
)

// HeadVerdicts are the stored reviews of a task.
type HeadVerdicts interface {
	Verdicts(ctx context.Context, taskIDs []bson.ObjectID) ([]*taskmodel.Comment, error)
	// SetNoSecondOpinion keeps on an ok whether it was left out, so that the task
	// goes on waiting for a review.
	SetNoSecondOpinion(ctx context.Context, commentID bson.ObjectID, missing bool) error
}

// HeadGate lets a head be merged only with an ok that counts on exactly this
// commit, whichever way its review was started. What counts is the release's
// rule (release.JudgeHead), plus: the reviewer is another model than the author.
type HeadGate struct {
	Verdicts HeadVerdicts
	// Models says why an ok is no second opinion, "" when it is one.
	Models interface {
		Missing(ctx context.Context, t *taskmodel.Task, repo, sha string, c *taskmodel.Comment) (string, error)
		// CodexWorked: a Codex session did part of the work, so Codex has seen it.
		CodexWorked(ctx context.Context, t *taskmodel.Task) (bool, error)
	}
	// Asked holds the head for the reviews that the project or the tier asks for,
	// and asks for one that is missing.
	Asked interface {
		MergeHold(ctx context.Context, t *taskmodel.Task, repo, sha string, ok *reaction.Accepted) (reaction.Hold, error)
	}
	// Records are the reviews that were asked for: a verdict of one ends its record.
	Records reaction.ByTask
}

var _ Reviews = (*HeadGate)(nil)

// codexWait is why an ok that is good for code is not enough. The task is told: who
// gave the ok sees no other reason why nothing is merged.
const codexWait = "it changes a skill, a command or an agent description, which needs an ok of a Codex session"

// MergeHold implements Reviews. A "back" is settled: only another review or a new
// commit helps. A missing ok is waited for, its verdict judges the head again.
func (g *HeadGate) MergeHold(ctx context.Context, t *taskmodel.Task, repo, sha string, codexOnly bool) (reaction.Hold, error) {
	said, saved, err := g.read(ctx, t.ID)
	if err != nil {
		return reaction.Hold{}, err
	}
	ok, block, err := g.accepted(ctx, t, repo, sha, said, saved, codexOnly)
	if err != nil {
		return reaction.Hold{}, err
	}
	if err = g.addCodex(ctx, t, repo, sha, said, ok); err != nil {
		return reaction.Hold{}, err
	}
	hold, err := g.Asked.MergeHold(ctx, t, repo, sha, ok)
	later := backAfter(said, ok, sha)
	switch {
	case err != nil:
		return reaction.Hold{}, err
	case block == nil && later != nil:
		why := "a review after the ok sent " + t.Key + " back and names no commit: another ok is needed"
		if later.Review.TakesBack != "" {
			why = "a reviewer took the ok on " + short(sha) + " back: another ok is needed"
		}
		return reaction.Hold{Why: why, Settled: true}, nil
	case block != nil && block.Reason == release.ReasonBack:
		return reaction.Hold{Why: block.Detail, Settled: true}, nil
	case hold.Why != "" || block == nil:
		hold.HeadOK = ok != nil && block == nil
		return hold, nil
	}
	return reaction.Hold{Why: block.Detail}, nil
}

// addCodex looks for an ok of Codex before the newest ok, which is of another model:
// a review that a tier asks of Codex is answered by that one. A back after it ends it.
func (g *HeadGate) addCodex(ctx context.Context, t *taskmodel.Task, repo, sha string, said []*taskmodel.Comment, ok *reaction.Accepted) error {
	if ok == nil || !ok.CodexAt.IsZero() {
		return nil
	}
	ofCodex := slices.DeleteFunc(slices.Clone(said), func(c *taskmodel.Comment) bool {
		v := release.VerdictOf(t.Key, c)
		return v.OK && !v.Codex
	})
	codex, _, err := g.qualifying(ctx, t, repo, sha, ofCodex, false)
	if err != nil {
		return err
	}
	if codex != nil && backAfter(said, codex, sha) == nil {
		ok.CodexAt = codex.CodexAt
	}
	return nil
}

// Weigh implements Reviews.
func (g *HeadGate) Weigh(ctx context.Context, t *taskmodel.Task, repo, sha string) error {
	said, saved, err := g.read(ctx, t.ID)
	if err != nil {
		return err
	}
	_, _, err = g.accepted(ctx, t, repo, sha, said, saved, false)
	return err
}

// Approved implements Reviews.
func (g *HeadGate) Approved(ctx context.Context, t *taskmodel.Task, repo, sha string) (bool, error) {
	said, saved, err := g.read(ctx, t.ID)
	if err != nil {
		return false, err
	}
	ok, _, err := g.accepted(ctx, t, repo, sha, said, saved, false)
	return ok != nil && backAfter(said, ok, sha) == nil, err
}

// Qualifies is Approved by the rules of a merge, and stores nothing: codexOnly as in
// MergeHold.
func (g *HeadGate) Qualifies(ctx context.Context, t *taskmodel.Task, repo, sha string, codexOnly bool) (bool, error) {
	said, saved, err := g.read(ctx, t.ID)
	if err != nil {
		return false, err
	}
	look := *g
	look.Verdicts = unmarked{g.Verdicts}
	ok, _, err := look.accepted(ctx, t, repo, sha, said, saved, codexOnly)
	return ok != nil && backAfter(said, ok, sha) == nil, err
}

// backAfter is the back without a commit that takes the ok away, nil also without an ok.
func backAfter(said []*taskmodel.Comment, ok *reaction.Accepted, head string) *taskmodel.Comment {
	if ok == nil {
		return nil
	}
	return release.BackWithoutCommit(said, head, ok.At)
}

// Version implements Reviews.
func (g *HeadGate) Version(ctx context.Context, taskID bson.ObjectID) (string, error) {
	said, err := g.Verdicts.Verdicts(ctx, []bson.ObjectID{taskID})
	if err != nil {
		return "", err
	}
	asked, err := g.Records.ByTask(ctx, taskID)
	if err != nil {
		return "", err
	}
	lines := make([]string, 0, len(said)+len(asked))
	for _, c := range said {
		lines = append(lines, fmt.Sprintf("verdict %s %s %s %t", c.ID.Hex(), c.Review.Verdict, c.Review.SHA, c.Review.ReviewerUnknown))
	}
	for i := range asked {
		r := &asked[i]
		ended := ""
		if r.EndedAt != nil {
			ended = r.EndedAt.UTC().Format(time.RFC3339Nano)
		}
		lines = append(lines, fmt.Sprintf("asked %s %s %s", r.ID.Hex(), r.State, ended))
	}
	slices.Sort(lines) // the store gives verdicts in no order
	return strings.Join(lines, "\n"), nil
}

// accepted finds the ok that lets the head merge, or what is in the way: first a back
// that no ok answers, then qualifying.
func (g *HeadGate) accepted(ctx context.Context, t *taskmodel.Task, repo, sha string, said []*taskmodel.Comment, records reaction.ByTask, codexOnly bool) (*reaction.Accepted, *release.Block, error) {
	// A hosted run stores its verdict before its comment: a back holds from then on.
	saved, err := reaction.WithSaved(ctx, records, t.ID, said)
	if err != nil {
		return nil, nil, err
	}
	all := make([]release.Verdict, 0, len(saved))
	for _, c := range saved {
		all = append(all, release.VerdictOf(t.Key, c))
	}
	if block := release.StandingBack(t.Key, sha, all); block != nil {
		return nil, block, nil
	}
	// A saved back newer than every ok: said, which the oks are picked from, lacks it.
	if block := release.JudgeNewest(t.Key, sha, all); block != nil && block.Reason == release.ReasonBack {
		return nil, block, nil
	}
	return g.qualifying(ctx, t, repo, sha, said, codexOnly)
}

// qualifying is the newest ok that may merge the head: one of the author's model is marked
// and passed over. With codexOnly so is every other ok, also a person's, and left unmarked.
func (g *HeadGate) qualifying(ctx context.Context, t *taskmodel.Task, repo, sha string, said []*taskmodel.Comment, codexOnly bool) (*reaction.Accepted, *release.Block, error) {
	why := ""
	for {
		verdicts := make([]release.Verdict, 0, len(said))
		newest := -1
		for i, c := range said {
			v := release.VerdictOf(t.Key, c)
			verdicts = append(verdicts, v)
			if v.AcceptsHead(sha) && (newest < 0 || !c.CreatedAt.Before(said[newest].CreatedAt)) {
				newest = i
			}
		}
		block := release.JudgeNewest(t.Key, sha, verdicts)
		if block != nil {
			if block.Reason == release.ReasonNoReview && why != "" {
				block.Detail = why
			}
			return nil, block, nil
		}
		if newest < 0 {
			return nil, nil, fmt.Errorf("the head %s of %s is accepted by no verdict", short(sha), t.Key)
		}
		missing, err := g.Models.Missing(ctx, t, repo, sha, said[newest])
		if err != nil {
			return nil, nil, err
		}
		if c := said[newest]; c.Review.NoSecondOpinion != (missing != "") {
			if err = g.Verdicts.SetNoSecondOpinion(ctx, c.ID, missing != ""); err != nil {
				return nil, nil, err
			}
		}
		if missing == "" && codexOnly && !verdicts[newest].Codex {
			// Codex may not review its own work, so when it took part the ok of the
			// other model is the whole review, also of agent texts.
			worked, err := g.Models.CodexWorked(ctx, t)
			if err != nil {
				return nil, nil, err
			}
			if !worked {
				missing = codexWait
			}
		}
		if missing == "" {
			ok := &reaction.Accepted{At: said[newest].CreatedAt}
			if verdicts[newest].Codex {
				ok.CodexAt = ok.At
			}
			return ok, nil, nil
		}
		if why == "" {
			why = missing
		}
		said = slices.Delete(slices.Clone(said), newest, newest+1)
	}
}
