package storage

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// awaiting are the heads of the open pull requests of t that have no ok. b.pulls is read.
func (e *Events) awaiting(ctx context.Context, b *board, t *taskmodel.Task) ([]string, error) {
	d := b.pulls[t.ID]
	if d == nil {
		return nil, nil
	}
	var heads []string
	for _, pr := range d.OwnPRs() {
		heads = append(heads, pr.HeadSHA)
	}
	if len(heads) < 2 {
		return heads, nil // the task has no ok, so its only head has none
	}
	rows, err := find[taskmodel.Comment](ctx, e.comments, bson.D{{Key: fieldTask, Value: t.ID}, {Key: "deletedAt", Value: nil}, {Key: fieldReview, Value: bson.D{{Key: "$ne", Value: nil}}}})
	if err != nil {
		return nil, err
	}
	rows = decidingHere(rows)
	said := make([]*taskmodel.Comment, len(rows))
	for i := range rows {
		said[i] = &rows[i]
	}
	var out []string
	for _, head := range heads {
		if !taskmodel.OKStandsOn(said, []string{head}) {
			out = append(out, head)
		}
	}
	return out, nil
}
