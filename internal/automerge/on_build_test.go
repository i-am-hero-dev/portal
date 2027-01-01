package automerge

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymocks "iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/delivery/model"
	eventmodel "iamhero.dev/internal/event/model"
)

// wokenAfter fails the first calls, as Temporal that is away does.
type wokenAfter struct {
	fails int
	got   []delivery.AutoMergeRequest
}

func (w *wokenAfter) Again(_ context.Context, r delivery.AutoMergeRequest) error {
	if w.fails > 0 {
		w.fails--
		return errors.New("temporal is away")
	}
	w.got = append(w.got, r)
	return nil
}

func buildEvent(t *testing.T, payload map[string]string) *eventmodel.Event {
	t.Helper()
	data, err := json.Marshal(payload)
	require.NoError(t, err)
	return &eventmodel.Event{TenantID: "u1", Data: data}
}

func TestBuildEvents_WakesForAnAskedBuild(t *testing.T) {
	id := bson.NewObjectID()
	rec := model.Delivery{TaskID: id, TaskKey: "DEMO-1", Builds: []model.HandBuild{
		{Repo: "acme/app", Number: 7, SHA: "a0", State: model.BuildRefused},
		{Repo: "acme/app", Number: 7, SHA: "a1", State: model.BuildAsked},
	}}
	records := deliverymocks.NewStorage(t)
	records.EXPECT().Find(ofTenant("u1"), id).Return(&rec, nil)
	start := &wokenAfter{fails: 1}
	on := &BuildEvents{Records: records, Start: start, Pauses: []time.Duration{0, 0}}

	require.NoError(t, on.On(context.Background(), buildEvent(t, map[string]string{"taskID": id.Hex(), delivery.BuildAskedKey: "true"})))

	require.Len(t, start.got, 1)
	assert.Equal(t, "a1", start.got[0].SHA)
}

func TestBuildEvents_LeavesOtherChangesAlone(t *testing.T) {
	start := &wokenAfter{}
	on := &BuildEvents{Start: start}

	require.NoError(t, on.On(context.Background(), buildEvent(t, map[string]string{"taskID": bson.NewObjectID().Hex()})))

	assert.Empty(t, start.got)
}
