package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// An open task page shows a link that an agent added or removed: the event
// names the Links panel.
func TestLinkEdit_RefreshesTheLinksPanel(t *testing.T) {
	id := bson.NewObjectID()
	const url = "https://example.com/standup"
	store := &mockStorage{findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
		return &taskmodel.Task{ID: id, TenantID: "tenant-1", Key: "DEMO-1"}, nil
	}}
	svc, pub := newTestService(t, store, &mockProjectStorage{})

	_, err := svc.AddLink(testCtx(), id.Hex(), taskmodel.Link{URL: url})
	require.NoError(t, err)
	_, err = svc.RemoveLink(testCtx(), id.Hex(), url)
	require.NoError(t, err)

	require.Len(t, pub.published, 2)
	for _, e := range pub.published {
		assert.Contains(t, e.Meta.TaskPanels, "links")
	}
}
