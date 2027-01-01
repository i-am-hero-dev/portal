package release

import (
	"context"
	"errors"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/errx"
)

// TaskPulls are the open pull requests of a task's record with what the reviews say.
type TaskPulls interface {
	PullsOf(ctx context.Context, rec *deliverymodel.Delivery) ([]Pull, error)
}

// BuildRecords keeps the wish for one more build.
type BuildRecords interface {
	Get(ctx context.Context, taskID bson.ObjectID) (*deliverymodel.Delivery, error)
	AskBuild(ctx context.Context, projectID bson.ObjectID, repo string, number int, sha string) error
}

// AskBuild asks for one more build of the open pull request of a task that pick names, only of
// the head sha with an ok. The button of the task page and rebuild_pr go through it.
func AskBuild(ctx context.Context, pulls TaskPulls, records BuildRecords, taskID, projectID bson.ObjectID,
	sha, missing string, pick func(Pull) bool) (Pull, error) {
	rec, err := records.Get(ctx, taskID)
	if err != nil && !errors.Is(err, delivery.ErrNotFound) {
		return Pull{}, err
	}
	open, err := pulls.PullsOf(ctx, rec)
	if err != nil {
		return Pull{}, err
	}
	at := slices.IndexFunc(open, pick)
	switch {
	case at < 0:
		return Pull{}, errx.Conflict(missing)
	case slices.IndexFunc(open[at+1:], pick) >= 0:
		return Pull{}, errx.Conflict("more than one open pull request has this head: ask with the button of the one you mean")
	case open[at].HeadSHA != sha:
		return Pull{}, errx.Conflict("the pull request has another commit now: look at it again")
	case open[at].Reviewed != ReviewOK:
		return Pull{}, errx.Conflict("the commit has no ok of a review")
	}
	return open[at], records.AskBuild(ctx, projectID, open[at].Repo, open[at].Number, sha)
}
