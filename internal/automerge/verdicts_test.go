package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/automerge/mocks/stores"
	taskmodel "iamhero.dev/internal/task/model"
)

// verdictList: the reviews in order; sameModel has the author's model; codex: Codex took part.
type verdictList struct {
	store     *stores.HeadVerdicts // it answers with the list
	list      []*taskmodel.Comment
	sameModel string
	codex     bool
}

func newVerdicts(t *testing.T, sameModel string) *verdictList {
	t.Helper()
	v := &verdictList{store: stores.NewHeadVerdicts(t), sameModel: sameModel}
	v.store.EXPECT().Verdicts(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, []bson.ObjectID) ([]*taskmodel.Comment, error) {
		return v.list, nil
	}).Maybe()
	v.store.EXPECT().SetNoSecondOpinion(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID, missing bool) error {
		for _, c := range v.list {
			if c.ID == id {
				c.Review.NoSecondOpinion = missing
			}
		}
		return nil
	}).Maybe()
	return v
}
