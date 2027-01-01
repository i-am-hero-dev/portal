package reaction

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Why no Claude model is picked. Nothing is guessed: the ok of a model that did a part of
// the work would count as a second opinion.
var (
	ErrPickUnknown = errx.Conflict("iamhero does not know which models did the work, so any Claude model may be one of them: a session may still be in its turn, then try again when it is over, else name an open session of another model")
	ErrPickNobody  = errx.Conflict("Sonnet and Fable both did a part of this work, and a hosted Claude review runs on no other model: name an open session of another model")
)

// askedReviewers are the models of a review that somebody asks for, the preferred one
// first. Opus is none of them, also when it is the only one that did not work.
var askedReviewers = []string{"claude-sonnet-5-6", "claude-fable-5-2"}

// ClaudePick chooses the Claude model that reviews a commit when somebody asks for one.
// All fields are required.
type ClaudePick struct {
	Authors AuthorsOf
	Commits Commits
	Repos   func(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	Now     func() time.Time
}

// Pick returns one of askedReviewers that did none of the work of t, not even as a helper.
func (p *ClaudePick) Pick(ctx context.Context, t *taskmodel.Task, sha string) (string, error) {
	if sha == "" { // a report review: there is no commit to find
		return p.independent(ctx, &Record{TaskID: t.ID, CreatedAt: p.Now(), OfReport: true})
	}
	repos, err := p.Repos(ctx, t.ProjectID)
	if err != nil {
		return "", fmt.Errorf("load the repos of the project: %w", err)
	}
	for _, repo := range repos {
		commit, ferr := p.Commits.Find(ctx, t.TenantID, repo, sha)
		if errors.Is(ferr, ErrNoCommit) {
			continue
		}
		if ferr != nil {
			return "", fmt.Errorf("find the commit to review: %w", ferr)
		}
		return p.independent(ctx, &Record{TaskID: t.ID, CreatedAt: p.Now(), CommittedAt: commit.madeAt()})
	}
	return "", errx.Conflict("the commit " + sha[:min(8, len(sha))] + " is in no repo of the project that the GitHub App can read")
}

// independent is the first asked reviewer that did none of the work of r.
func (p *ClaudePick) independent(ctx context.Context, r *Record) (string, error) {
	a, err := p.Authors.Authors(ctx, r)
	if errors.Is(err, ErrAuthorUnknown) {
		return "", ErrPickUnknown
	}
	if err != nil {
		return "", fmt.Errorf("find the models that did the work: %w", err)
	}
	if m := firstIndependent(askedReviewers, slices.Concat(a.Main, a.Helpers)); m != "" {
		return m, nil
	}
	return "", ErrPickNobody
}
