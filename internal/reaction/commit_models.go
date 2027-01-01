package reaction

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// CommitModels tells which models had a hand in one commit of a default branch. All fields
// are required.
type CommitModels struct {
	Epic       *EpicModels
	Deliveries interface {
		WithCommits(ctx context.Context, shas []string) ([]deliverymodel.Delivery, error)
	}
	Task func(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
}

// Wrote names the authors of the tasks whose work the commit is, helpers included. That is
// more than who wrote this one commit, never less. ErrAuthorUnknown: it is the work of no
// task, or one of the tasks has no author that can be named.
func (c *CommitModels) Wrote(ctx context.Context, repo, sha string) ([]string, error) {
	recs, err := c.Deliveries.WithCommits(ctx, []string{sha})
	if err != nil {
		return nil, fmt.Errorf("find whose work %s is: %w", sha, err)
	}
	// The merge of a pull request may bring commits of other tasks.
	brought := []string{sha}
	for i := range recs {
		for j := range recs[i].PRs {
			if p := &recs[i].PRs[j]; p.MergeSHA == sha && strings.EqualFold(p.Repo, repo) {
				if len(p.Commits) == 0 { // not read yet
					return nil, ErrAuthorUnknown
				}
				brought = append(brought, p.Commits...)
			}
		}
	}
	if len(brought) > 1 {
		if recs, err = c.Deliveries.WithCommits(ctx, brought); err != nil {
			return nil, fmt.Errorf("find whose work the merge %s brought: %w", sha, err)
		}
	}
	owns := func(d *deliverymodel.Delivery, sha string) bool {
		return slices.ContainsFunc(d.Commits, func(k deliverymodel.Commit) bool { //nolint:gocritic // a record has few
			return !k.Mention && k.SHA == sha && strings.EqualFold(k.Repo, repo)
		})
	}
	for _, b := range brought { // also a commit of a pull request that is the work of no task
		if !slices.ContainsFunc(recs, func(d deliverymodel.Delivery) bool { return owns(&d, b) }) { //nolint:gocritic // few
			return nil, ErrAuthorUnknown
		}
	}
	var out []string
	for i := range recs {
		if !slices.ContainsFunc(brought, func(b string) bool { return owns(&recs[i], b) }) {
			continue
		}
		t, err := c.Task(ctx, recs[i].TaskID)
		if xe := (*errx.Error)(nil); errors.As(err, &xe) && xe.Kind() == errx.KindNotFound {
			return nil, ErrAuthorUnknown
		}
		if err != nil {
			return nil, fmt.Errorf("load the task of the commit: %w", err)
		}
		wrote, err := c.Epic.wrote(ctx, t, recs)
		if errors.Is(err, ErrNoCommit) { // gone, or in a repo that iamhero may not read
			return nil, ErrAuthorUnknown
		}
		if err != nil {
			return nil, err
		}
		if len(wrote) == 0 {
			return nil, ErrAuthorUnknown
		}
		for _, m := range wrote {
			out = addModel(out, m)
		}
	}
	if len(out) == 0 {
		return nil, ErrAuthorUnknown
	}
	return out, nil
}

// IndependentClaude is Independent among the Claude models only.
func IndependentClaude(worked []string) string { return firstIndependent(reviewers, worked) }

// firstIndependent is the first of the models whose family did not work, "" without one.
func firstIndependent(models, worked []string) string {
	for _, r := range models {
		if !slices.ContainsFunc(worked, func(m string) bool { return vendorFamily(m) == vendorFamily(r) }) {
			return r
		}
	}
	return ""
}
