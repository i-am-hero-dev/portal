package refresh

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// Candidates answers which commit of a project may ship now.
type Candidates interface {
	Candidate(ctx context.Context, projectID bson.ObjectID) (*release.State, error)
}

// Tags puts the tag release/<sha> on the commit that may ship; the workflow of
// the repo that listens for such tags deploys it. Reads of one repo never run at
// once, so neither do these.
type Tags struct {
	Repos      []string // owner/name, lower-case: only these are tagged
	Candidates Candidates
	Steps      release.Steps
	GitHub     release.Tagger
}

// tagAgain is how long a tag has to lead to a deploy. After it a commit that
// still is the candidate gets its tag once more: its run was skipped while the
// commit was on hold, gave its place in the queue to a newer one, or never came.
// Longer than a run takes, so none that still works gets a second one behind it.
const tagAgain = 90 * time.Minute

// How a tag that was not put is kept. After notTaggedAgain the old tag may still
// be there, so the next try has to remove it too: only a new tag starts a run.
// After notTagged a tag that is there is the one iamhero just put, although the
// answer of GitHub was lost: to remove it would start a second run.
const (
	notTagged      = "not_tagged"
	notTaggedAgain = "not_tagged_again"
)

// saveTime bounds storing how the tagging ended.
const saveTime = 5 * time.Second

// tag tags the project's candidate and keeps that as a step of the commit. A
// failure is a failed step, which the orchestrator is told of.
func (g *Tags) tag(ctx context.Context, l *model.Line, log *zap.Logger) error {
	if g == nil || !slices.Contains(g.Repos, l.Repo) {
		return nil
	}
	st, err := g.Candidates.Candidate(ctx, l.ProjectID)
	if err != nil {
		return err
	}
	c := st.Answer.Candidate
	if c == nil || st.Line.Repo != l.Repo {
		return nil
	}
	steps, err := g.Steps.Of(ctx, l.ProjectID, c.SHA)
	if err != nil {
		return err
	}
	release.ProveTag(l.Repo, steps) // else a failure from now on would look like the old one
	now := utc.Now()
	due, again := tagDue(steps, now)
	if !due {
		return nil
	}
	err = g.GitHub.TagRelease(ctx, l.TenantID, l.ProjectID, l.Repo, c.SHA, again)
	s := &model.Step{
		ProjectID: l.ProjectID, SHA: c.SHA, Name: model.StepTag, Conclusion: "success", Keys: c.Keys,
		URL: release.TagURL(l.Repo, c.SHA), At: now, SeenAt: now,
	}
	// Stored also when the waiter stops or the time of the read is over. If it is
	// not, a later read tags once more: at worst one more run, and its check
	// before the deploy looks at the commit again.
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTime)
	defer cancel()
	if err == nil {
		logctx.L(ctx, log).Info("release candidate tagged", zap.String("commit", c.SHA), zap.Bool("again", again))
		return g.Steps.Save(end, s)
	}
	logctx.L(ctx, log).Warn("release candidate not tagged", zap.String("commit", c.SHA), zap.Error(err))
	s.Failed, s.Conclusion, s.URL = true, notTagged, ""
	if again && !errors.Is(err, release.ErrOldTagGone) {
		s.Conclusion = notTaggedAgain
	}
	if i := slices.IndexFunc(steps, func(o model.Step) bool { return o.Name == model.StepTag && o.Failed }); i >= 0 {
		others, put, serr := g.since(end, l, &steps[i])
		if serr != nil {
			return errors.Join(serr, g.Steps.Save(end, s)) // told twice at worst
		}
		if len(others) == 0 && steps[i].Conclusion == s.Conclusion {
			return nil
		}
		if !put {
			s.SeenAt = steps[i].SeenAt // each failure that is seen anew wakes the orchestrator
		}
	}
	return g.Steps.Save(end, s)
}

// since returns the tags of other commits after a failed one, and whether one of
// them was put. That ended the failure, so the next one is new.
func (g *Tags) since(ctx context.Context, l *model.Line, failed *model.Step) (others []model.Step, put bool, err error) {
	if others, err = g.Steps.Since(ctx, l.ProjectID, model.StepTag, failed.At); err != nil {
		return nil, false, err
	}
	for i := range others {
		steps, serr := g.Steps.Of(ctx, l.ProjectID, others[i].SHA)
		if serr != nil {
			return nil, false, serr
		}
		release.ProveTag(l.Repo, steps)
		put = put || slices.ContainsFunc(steps, func(o model.Step) bool { return o.Name == model.StepTag && !o.Failed })
	}
	return others, put, nil
}

// tagDue reports whether the candidate gets its tag now, and whether it had one
// before. A run that failed waits for a person or an agent, who reads its log and
// runs it again or mends the code.
func tagDue(steps []model.Step, now time.Time) (due, again bool) {
	var last time.Time
	for i := range steps {
		s := &steps[i]
		switch s.Name {
		case model.StepDeploy, model.StepDeployCheck:
			if s.Failed {
				return false, false
			}
			again = true // it ran for a tag, also when that was not stored
		case model.StepTag:
			if s.Failed {
				again = s.Conclusion == notTaggedAgain
				continue // GitHub may take it at the next read
			}
			again = true
		default:
			continue
		}
		if s.At.After(last) {
			last = s.At
		}
	}
	return now.Sub(last) >= tagAgain, again
}

// tagCandidate does not hold up the read, which is stored by now: the next read
// looks for the candidate again.
func (a *Activity) tagCandidate(ctx context.Context, l *model.Line) {
	log := a.Log.With(zap.String("repo", l.Repo), zap.String("project_id", l.ProjectID.Hex()))
	if err := a.Tags.tag(ctx, l, log); err != nil {
		logctx.L(ctx, log).Warn("release candidate not looked at for a tag", zap.Error(err))
	}
}
