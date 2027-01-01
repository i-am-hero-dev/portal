package prcommits

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/utc"
)

// landIn lands pr, which went into another branch, when the pull request of that branch
// is on the default one already: its list was read before this merge was told. The branch
// only finds it; whether pr was in the merge, the list says.
func (a *Activity) landIn(ctx context.Context, rec *model.Delivery, pr *model.PR) error {
	if pr.Base == "" || pr.MergeSHA == "" {
		return nil
	}
	recs, err := a.Records.WithPRBranch(ctx, rec.ProjectID, pr.Base)
	if err != nil {
		return fmt.Errorf("find the pull request that PR #%d went in with: %w", pr.Number, err)
	}
	for i := range recs {
		for j := range recs[i].PRs {
			with := &recs[i].PRs[j]
			if !strings.EqualFold(with.Repo, pr.Repo) || with.State != model.PRMerged || !slices.Contains(with.Commits, pr.MergeSHA) {
				continue
			}
			if via := recs[i].MergeCommit(with); via != nil {
				_, err = a.land(ctx, rec, pr, via, recs[i].TaskID)
				return err
			}
		}
	}
	return nil
}

// bring lands the pull requests that went into the branch of pr before pr came to the
// default branch, and those that went into theirs. The list that GitHub gave of pr says
// which: the name of the branch does not tell one that came later. seen has the merges
// that are done.
func (a *Activity) bring(ctx context.Context, rec *model.Delivery, pr *model.PR, seen map[string]bool) error {
	via := rec.MergeCommit(pr)
	if via == nil {
		return nil // it went into another branch itself, and lands with that one
	}
	for part := range slices.Chunk(pr.Commits, delivery.MaxDeployCommits) {
		recs, err := a.Records.WithCommits(ctx, part)
		if err != nil {
			return fmt.Errorf("find what went into the branch of PR #%d: %w", pr.Number, err)
		}
		for i := range recs {
			for j := range recs[i].PRs {
				in := &recs[i].PRs[j]
				key := recs[i].TaskID.Hex() + in.MergeSHA
				if in.State != model.PRMerged || in.Base == "" || !strings.EqualFold(in.Repo, pr.Repo) || !slices.Contains(part, in.MergeSHA) || seen[key] {
					continue
				}
				seen[key] = true
				d, err := a.land(ctx, &recs[i], in, via, rec.TaskID)
				if err != nil {
					return err
				}
				if err = a.bring(ctx, d, d.FindPR(in.Repo, in.Number), seen); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// land records that pr of the task of rec came to the default branch with via, a commit
// that the task from has, and has the task looked at. It is safe to repeat. The commit is saved
// before the releases are read: a deploy marker that comes in between finds it. They are
// read after the record they go into, whose version a rollback moves when it is done.
func (a *Activity) land(ctx context.Context, rec *model.Delivery, pr *model.PR, via *model.Commit, from bson.ObjectID) (*model.Delivery, error) {
	if _, _, err := delivery.Change(ctx, a.Records, rec, func(d *model.Delivery) bool { return touched(d, d.LandWith(pr.Repo, pr.Number, via)) }); err != nil {
		return nil, err
	}
	var unread error
	d, _, err := delivery.Change(ctx, a.Records, rec, func(d *model.Delivery) bool {
		var of *model.Delivery
		if of, unread = a.Records.Find(ctx, from); unread != nil {
			return false
		}
		return touched(d, d.TakeReleases(via.SHA, of))
	})
	if err != nil {
		return nil, err
	}
	if unread != nil {
		return nil, fmt.Errorf("load the record of the merge: %w", unread)
	}
	if _, all := d.AllMerged(); all && a.Looks != nil {
		if err = a.Looks.Look(ctx, d.TaskID); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// touched sets the time of a record that changed: the list of what is not deployed goes
// by it.
func touched(d *model.Delivery, changed bool) bool {
	if changed {
		d.UpdatedAt = utc.Now()
	}
	return changed
}
