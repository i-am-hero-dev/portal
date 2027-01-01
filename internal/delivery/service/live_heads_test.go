package service_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/service"
	"iamhero.dev/pkg/tenant"
)

// GitHub decides which pull request is open and where it ends, not the record.
func TestLiveHeads(t *testing.T) {
	id := bson.NewObjectID()
	pr := func(n int, state string) model.PR {
		return model.PR{Repo: "acme/portal", Number: n, State: state, HeadSHA: "aaaaaaa", Branch: "hero/DEMO-1"}
	}
	for name, c := range map[string]struct {
		live model.Live
		err  error
		want []string
		past bool
	}{
		"reset or pushed":   {live: model.Live{SHA: "bbbbbbb", State: model.PROpen}, want: []string{"bbbbbbb"}},
		"closed there":      {live: model.Live{SHA: "aaaaaaa", State: model.PRClosed}},
		"merged there":      {live: model.Live{SHA: "aaaaaaa", State: model.PRMerged}},
		"merged past it":    {live: model.Live{SHA: "bbbbbbb", State: model.PRMerged}, past: true},
		"GitHub not answer": {err: errors.New("503")},
	} {
		t.Run(name, func(t *testing.T) {
			store, github := mocks.NewStorage(t), mocks.NewPRHeads(t)
			// The record has it closed: it is asked about, since it can be open again.
			store.EXPECT().Find(mock.Anything, id).Return(&model.Delivery{TaskKey: "DEMO-1", PRs: []model.PR{pr(7, model.PRClosed)}}, nil)
			github.EXPECT().Head(mock.Anything, "alice", "acme/portal", 7).Return(c.live, c.err)

			got, err := service.LiveHeads{Storage: store, GitHub: github}.OpenHeads(tenant.Set(t.Context(), "alice"), []bson.ObjectID{id})

			require.Equal(t, c.err != nil, err != nil)
			assert.Equal(t, c.want, got[id].Last)
			assert.Equal(t, c.past, got[id].MergedPast("aaaaaaa"))
		})
	}
}
