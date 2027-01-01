package automerge

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// WaitingRecords finds all delivery records of a project with a PR that waits
// for a reason that starts with why.
type WaitingRecords interface {
	WaitingAutoMerges(ctx context.Context, projectID bson.ObjectID, why string) ([]model.Delivery, error)
}

// Again judges a waiting PR once more, now.
type Again interface {
	Again(ctx context.Context, req delivery.AutoMergeRequest) error
}

// Waker starts the auto-merge of the PRs that waited for a tier file again.
type Waker struct {
	Records WaitingRecords
	Start   Again
}

// Wake is called after the tier file was read for these projects, also when the
// read failed: a PR that has to go on waiting then says so on its task. It can
// be repeated.
func (w *Waker) Wake(ctx context.Context, uses []tasktier.RepoUse) error {
	var failed []error
	for _, u := range uses {
		if err := w.project(tenant.Set(ctx, u.TenantID), u); err != nil {
			failed = append(failed, fmt.Errorf("wake the waiting PRs of project %s: %w", u.ProjectID.Hex(), err))
		}
	}
	return errors.Join(failed...)
}

func (w *Waker) project(ctx context.Context, u tasktier.RepoUse) error {
	recs, err := w.Records.WaitingAutoMerges(ctx, u.ProjectID, tasktier.FileWaitPrefix)
	if err != nil {
		return err
	}
	var failed []error
	for i := range recs {
		for j := range recs[i].AutoMerges {
			e := &recs[i].AutoMerges[j]
			if e.Outcome != model.AutoMergeWaiting || !strings.HasPrefix(e.Reason, tasktier.FileWaitPrefix) {
				continue
			}
			failed = append(failed, w.Start.Again(ctx, delivery.AutoMergeRequest{
				TenantID: u.TenantID, ProjectID: u.ProjectID, TaskID: recs[i].TaskID, Repo: e.Repo, PR: e.Number, SHA: e.SHA,
			}))
		}
	}
	return errors.Join(failed...)
}
