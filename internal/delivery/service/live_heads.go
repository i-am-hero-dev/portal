package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// LiveHeads are Commits.OpenHeads as GitHub has them: the stored ones wait for a webhook,
// which can be late or lost. It calls GitHub, so it is never for a page.
type LiveHeads struct {
	Storage delivery.Storage
	GitHub  delivery.PRHeads
}

// OpenHeads returns the last commits of the pull requests that GitHub has open. It reads the
// closed ones of the record too: one can be open again. ctx carries the tenant.
func (l LiveHeads) OpenHeads(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]taskmodel.PullHeads, error) {
	out := map[bson.ObjectID]taskmodel.PullHeads{}
	for _, id := range taskIDs {
		d, err := l.Storage.Find(ctx, id)
		if errors.Is(err, delivery.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("load the delivery record: %w", err)
		}
		merged := d.MergedOwnPRs() // final: the record needs no second look
		var heads taskmodel.PullHeads
		for _, pr := range d.Unmerged() {
			live, err := l.GitHub.Head(ctx, tenant.Get(ctx), pr.Repo, pr.Number)
			if errors.Is(err, delivery.ErrNoAccess) && pr.State == model.PRClosed {
				continue // an old one in a repo the App lost must not stop the others
			}
			if err != nil {
				return nil, fmt.Errorf("read PR #%d of %s: %w", pr.Number, pr.Repo, err)
			}
			switch live.State {
			case model.PROpen:
				heads.Last = append(heads.Last, live.SHA)
			case model.PRMerged:
				merged = append(merged, &model.PR{HeadSHA: live.SHA, OldHeads: append(slices.Clone(pr.OldHeads), pr.HeadSHA)})
			}
		}
		heads.Replaced = replacedIn(merged)
		if len(heads.Last) > 0 || len(heads.Replaced) > 0 {
			out[id] = heads
		}
	}
	return out, nil
}
