package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	releasemocks "iamhero.dev/internal/release/service/mocks"
	"iamhero.dev/pkg/tenant"
)

type countedLooks struct{ closes, merges int }

func (c *countedLooks) Look(context.Context, bson.ObjectID) error { c.closes++; return nil }

func (c *countedLooks) Again(context.Context, delivery.AutoMergeRequest) error { //nolint:gocritic // the interface
	c.merges++
	return nil
}

// The ok came after the merge: the looks of the merge are over, so the verdict asks for one.
func TestOpenPRs_AnOkAfterTheMerge(t *testing.T) {
	merged := model.PR{Repo: "acme/app", Number: 1, State: model.PRMerged, HeadSHA: "a", Branch: "hero/DEMO-1"}
	open := model.PR{Repo: "acme/app", Number: 2, State: model.PROpen, HeadSHA: "b", Branch: "hero/DEMO-1"}
	for name, c := range map[string]struct {
		prs  []model.PR
		want countedLooks
	}{
		"all merged":          {[]model.PR{merged}, countedLooks{closes: 1}},
		"another one is open": {[]model.PR{merged, open}, countedLooks{merges: 1}},
		"none":                {nil, countedLooks{}},
	} {
		t.Run(name, func(t *testing.T) {
			got := &countedLooks{}
			id, store := bson.NewObjectID(), releasemocks.NewDeliveries(t)
			store.EXPECT().Find(ofTenant("acme"), id).Return(&model.Delivery{TaskID: id, TaskKey: "DEMO-1", PRs: c.prs}, nil).Once()
			o := &OpenPRs{Records: store, Start: got, Merged: got}
			require.NoError(t, o.Task(tenant.Set(t.Context(), "acme"), id))
			assert.Equal(t, c.want, *got)
		})
	}
}
