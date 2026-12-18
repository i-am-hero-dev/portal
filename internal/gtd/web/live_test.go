package web

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/utc"
)

// fakeLive records how often it is asked: a list page must cost one call.
type fakeLive struct {
	m     model.LivenessMap
	calls int
	ids   []bson.ObjectID
}

func (f *fakeLive) LivenessFor(_ context.Context, ids []bson.ObjectID) (model.LivenessMap, error) {
	f.calls++
	f.ids = ids
	return f.m, nil
}

func TestHandler_AddLiveness_OneBatchForAllRows(t *testing.T) {
	a, b, c := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	f := &fakeLive{m: model.LivenessMap{
		a: {State: model.LivenessActive, LastEventAt: utc.Now().Add(-time.Minute), LastTool: "<img src=x onerror=alert(1)>", Sessions: 1},
		c: {State: model.LivenessIdle, LastEventAt: utc.Now().Add(-5 * time.Hour), Sessions: 1},
	}}
	h := &Handler{log: zap.NewNop(), live: f}
	rows := []TaskRow{{ID: a.Hex(), Key: "A-1"}, {ID: b.Hex(), Key: "A-2"}, {ID: c.Hex(), Key: "A-3"}}

	h.addLiveness(context.Background(), rows)

	assert.Equal(t, 1, f.calls)
	assert.Len(t, f.ids, 3)
	require.NotNil(t, rows[0].Live)
	assert.Equal(t, "active", rows[0].Live.State)
	assert.Nil(t, rows[1].Live, "never worked on: nothing rendered")
	require.NotNil(t, rows[2].Live)
	assert.Equal(t, "idle", rows[2].Live.State)

	var out bytes.Buffer
	require.NoError(t, TaskRowItem(rows[0]).Render(context.Background(), &out))
	assert.NotContains(t, out.String(), "<img", "agent-written tool name is escaped in the tooltip and label")
	assert.Contains(t, out.String(), "t-live-active")
	out.Reset()
	require.NoError(t, TaskRowItem(rows[1]).Render(context.Background(), &out))
	assert.NotContains(t, out.String(), "t-live")
}

func TestHandler_AddLiveness_Disabled(t *testing.T) {
	h := &Handler{log: zap.NewNop()}
	rows := []TaskRow{{ID: bson.NewObjectID().Hex()}}
	h.addLiveness(context.Background(), rows)
	assert.Nil(t, rows[0].Live)
}
