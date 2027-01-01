package delivery

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
)

// SquashOf returns the keys of the project's tasks that have a pull request of repo into
// the default branch merged as sha; nil when there is none.
func SquashOf(ctx context.Context, st Storage, projectID bson.ObjectID, repo, sha string) ([]string, error) {
	recs, err := st.WithMerge(ctx, sha)
	if err != nil {
		return nil, fmt.Errorf("find the pull request merged as %s: %w", sha, err)
	}
	var keys []string
	for i := range recs {
		if recs[i].ProjectID == projectID && recs[i].MergedToDefaultAs(repo, sha) {
			keys = append(keys, recs[i].TaskKey)
		}
	}
	return keys, nil
}

// UntieSquash takes sha out of the project's records that hold it only by a message, on
// the default branch or on a branch that took it from there, once a pull request of repo
// into it is known to have been merged as sha (model.DropSquash). Everybody who writes
// calls it afterwards: the push after its commits, the close and the auto-merge after the
// merge. Whichever comes last sees the other. A second call changes nothing. change is
// Change, with what the caller does around it.
func UntieSquash(ctx context.Context, st Storage, projectID bson.ObjectID, repo, sha string,
	change func(ctx context.Context, of *model.Delivery, fn func(*model.Delivery) bool) error,
) error {
	if sha == "" {
		return nil
	}
	if keys, err := SquashOf(ctx, st, projectID, repo, sha); err != nil || len(keys) == 0 {
		return err
	}
	recs, err := st.WithCommits(ctx, []string{sha})
	if err != nil {
		return fmt.Errorf("find the tasks with %s: %w", sha, err)
	}
	for i := range recs {
		if recs[i].ProjectID != projectID {
			continue
		}
		if err = change(ctx, &recs[i], func(d *model.Delivery) bool { return d.DropSquash(repo, sha) }); err != nil {
			return err
		}
	}
	return nil
}
