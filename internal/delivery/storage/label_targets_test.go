//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

func TestMongo_LabelTargets(t *testing.T) {
	store := openStore(t)
	save := func(user, key string, opened bool, states ...string) {
		t.Helper()
		d := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: key, ProjectID: bson.NewObjectID()}
		for i, state := range states {
			d.PRs = append(d.PRs, model.PR{Repo: "acme/app", Number: i + 1, State: state})
		}
		if opened {
			d.Opened = []model.OpenedPR{{Repo: "acme/app", Number: 9}}
		}
		require.NoError(t, store.Save(tenant.Set(context.Background(), user), d))
	}
	save("alice", "DEMO-1", false, model.PROpen)
	save("bob", "DEMO-2", false, model.PRClosed)
	save("alice", "DEMO-3", true)
	save("alice", "DEMO-4", false, model.PRMerged)
	save("alice", "DEMO-5", false)

	got, err := store.LabelTargets(context.Background())
	require.NoError(t, err)
	var keys []string
	for i := range got {
		keys = append(keys, got[i].TaskKey)
		assert.NotEmpty(t, got[i].TenantID)
	}
	assert.ElementsMatch(t, []string{"DEMO-1", "DEMO-2", "DEMO-3"}, keys)

	// who has a pull request: every project of the tenant, also one only opened, no other tenant
	for number, want := range map[int][]string{1: {"DEMO-1", "DEMO-4"}, 9: {"DEMO-3"}} {
		held, err := store.HoldingPR(tenant.Set(context.Background(), "alice"), number)
		require.NoError(t, err)
		keys = nil
		for i := range held {
			keys = append(keys, held[i].TaskKey)
		}
		assert.ElementsMatch(t, want, keys, number)
	}
}
