package main

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/secscan"
	walmocks "iamhero.dev/internal/wal/mocks"
	walmodel "iamhero.dev/internal/wal/model"
	"iamhero.dev/pkg/tenant"
)

// The wired reports store an entry in the WAL of a project of the tenant's own list,
// under the key that keeps a repeat out.
func TestScanReportsOver_StoresInTheWAL(t *testing.T) {
	id := bson.NewObjectID()
	p := &projectmodel.Project{ID: id, TenantID: "alice", Key: "DEMO"}
	projects, store := projectmocks.NewBriefReader(t), walmocks.NewStorage(t)
	projects.EXPECT().FindByID(mock.Anything, id).Return(p, nil)
	projects.EXPECT().BriefByTenant(mock.Anything).Return([]*projectmodel.Project{p}, nil)
	var stored []*walmodel.Entry
	store.EXPECT().Insert(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, e *walmodel.Entry) (bool, error) {
		stored = append(stored, e)
		return true, nil
	}).Once()

	log := zap.NewNop()
	broken := errors.New("no index")
	_, err := scanReportsOver(t.Context(), func(context.Context) error { return broken }, store, projects, event.NewNoopPublisher(log), log)
	require.ErrorIs(t, err, broken, "without its index a repeat would be stored")
	indexed := 0
	reports, err := scanReportsOver(t.Context(), func(context.Context) error { indexed++; return nil }, store, projects, event.NewNoopPublisher(log), log)
	require.NoError(t, err)
	require.Equal(t, 1, indexed)
	r := &secscan.Report{Key: "k", Title: "Security scan: complete", Body: "b"}
	require.NoError(t, reports.Add(tenant.Set(t.Context(), "alice"), id, r))
	require.Len(t, stored, 1)
	e := stored[0]
	assert.Equal(t, []string{"alice", "DEMO", "NOTE", "Security scan", r.Title, "b", "k"},
		[]string{e.TenantID, e.ProjectKey, string(e.Kind), e.Author, e.Title, e.Body, e.ImportKey})
}
