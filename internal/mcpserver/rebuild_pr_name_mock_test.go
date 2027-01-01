package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	apitokenmodel "iamhero.dev/internal/apitoken/model"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/release"
	releasemocks "iamhero.dev/internal/release/handlers/mocks"
	pullmocks "iamhero.dev/internal/release/mocks"
	"iamhero.dev/pkg/actor"
)

// In a shared tenant the history shows no private name of a key, and two keys of one name
// stay apart by their ids.
func TestMCP_RebuildPR_NamesTheKeyForTheTeam(t *testing.T) {
	r := newRig(t)
	pulls, records := pullmocks.NewTaskPulls(t), releasemocks.NewRecords(t)
	r.serve(func(s *mcpserver.Server) { s.WithRebuild(pulls, records) })
	open := []release.Pull{{PR: &deliverymodel.PR{Repo: "acme/app", Number: 7, HeadSHA: "a1", Branch: "hero/WORK-1"}, Reviewed: release.ReviewOK}}
	records.EXPECT().Get(mock.Anything, r.work.ID).Return(&deliverymodel.Delivery{}, nil)
	pulls.EXPECT().PullsOf(mock.Anything, mock.Anything).Return(open, nil)
	var named []string
	records.EXPECT().AskBuild(mock.Anything, r.work.ProjectID, "acme/app", 7, "a1").
		RunAndReturn(func(ctx context.Context, _ bson.ObjectID, _ string, _ int, _ string) error {
			named = append(named, actor.FromContext(ctx, "").Name)
			return nil
		}).Twice()

	var want []string
	for range 2 {
		key := roleKey(apitokenmodel.KeyProjectManager)
		key.Name, key.UserID, key.TenantID = "alice laptop", "alice", "acme"
		r.as = asToken(key)
		r.must("rebuild_pr", map[string]any{"task_key": "WORK-1", "sha": "a1"})
		want = append(want, "a member's agent · key "+key.KeyID())
	}
	assert.Equal(t, want, named)
	assert.NotEqual(t, named[0], named[1])
}
