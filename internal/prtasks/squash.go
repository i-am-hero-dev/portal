package prtasks

import (
	"context"
	"fmt"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/utc"
)

// dropSquash takes the commit that the pull request was merged as out of every task that
// holds it only because its message names it. The event of the close does that when the
// branch names a task; when only commits do, no record had the pull request by then.
func (a *Activity) dropSquash(ctx context.Context, in *Input, src *model.PR) error {
	if src.State != model.PRMerged || src.Base != "" || src.MergeSHA == "" {
		return nil
	}
	tied, err := a.records(ctx, in)
	if err != nil || len(tied) == 0 {
		return err
	}
	recs, err := a.Records.WithCommits(ctx, []string{src.MergeSHA})
	if err != nil {
		return fmt.Errorf("find the tasks with the merge of PR #%d: %w", in.PR.Number, err)
	}
	for i := range recs {
		if recs[i].ProjectID != in.ProjectID {
			continue
		}
		if err = a.dropFrom(ctx, &recs[i], in.PR.Repo, src.MergeSHA); err != nil {
			return err
		}
	}
	return nil
}

// dropFrom takes the commit out of one record. The task may have waited for an ok of that
// commit only, so it is looked at. Until that is asked for the commit stays, as a mention:
// a run that is repeated asks again.
func (a *Activity) dropFrom(ctx context.Context, of *model.Delivery, repo, sha string) error {
	var left bool
	d, _, err := delivery.Change(ctx, a.Records, of, func(d *model.Delivery) (changed bool) {
		if changed, left = d.LeaveSquash(repo, sha); changed {
			d.UpdatedAt = utc.Now()
		}
		return changed
	})
	if err != nil || !left {
		return err
	}
	if err = a.look(ctx, d); err != nil {
		return err
	}
	_, _, err = delivery.Change(ctx, a.Records, of, func(d *model.Delivery) bool {
		if !d.DropSquash(repo, sha) {
			return false
		}
		d.UpdatedAt = utc.Now()
		return true
	})
	return err
}
