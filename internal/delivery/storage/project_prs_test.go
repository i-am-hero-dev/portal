//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

func TestMongo_HasPRs(t *testing.T) {
	store, ctx := openStore(t), tenant.Set(t.Context(), "alice")
	for name, tc := range map[string]struct {
		rec  model.Delivery
		want bool
	}{
		"only a commit":            {rec: model.Delivery{Commits: []model.Commit{{Repo: "acme/app", SHA: "a1", OnDefault: true}}}},
		"a merged pull request":    {rec: model.Delivery{PRs: []model.PR{{Repo: "acme/app", Number: 4, State: model.PRMerged}}}, want: true},
		"one that iamhero opened":  {rec: model.Delivery{Opened: []model.OpenedPR{{Repo: "acme/app", Number: 5}}}, want: true},
		"the one was taken off it": {rec: model.Delivery{PRs: []model.PR{}}},
	} {
		t.Run(name, func(t *testing.T) {
			project := bson.NewObjectID()
			tc.rec.TaskID, tc.rec.TaskKey, tc.rec.ProjectID = bson.NewObjectID(), "DEMO-1", project
			require.NoError(t, store.Save(ctx, &tc.rec))
			got, err := store.HasPRs(ctx, project)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			got, err = store.HasPRs(tenant.Set(t.Context(), "bob"), project)
			require.NoError(t, err)
			assert.False(t, got, "of another tenant")
			got, err = store.HasPRs(ctx, bson.NewObjectID())
			require.NoError(t, err)
			assert.False(t, got, "of another project")
		})
	}
}
