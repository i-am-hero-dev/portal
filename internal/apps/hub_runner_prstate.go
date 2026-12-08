package apps

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
)

// PRState is the task's PR state for the runner's sweep: "merged" when a PR
// of it was merged (GitHub says so, squash and rebase included), "closed"
// when its PRs were closed without a merge, else "".
func (p taskPRs) PRState(ctx context.Context, taskID bson.ObjectID) (string, error) {
	rec, err := p.svc.Get(ctx, taskID)
	if errors.Is(err, delivery.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	closed := len(rec.PRs) > 0
	for i := range rec.PRs {
		switch rec.PRs[i].State {
		case deliverymodel.PRMerged:
			return "merged", nil
		case deliverymodel.PRClosed:
		default:
			closed = false
		}
	}
	if closed {
		return "closed", nil
	}
	return "", nil
}
