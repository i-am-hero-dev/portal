//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg/mgtest"
	"iamhero.dev/pkg/tenant"
)

func TestMongo_CIDueAnywhere(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(t.Context()))
	noon := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	save := func(who, key string, marks ...*model.CIDue) {
		d := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: key}
		for i, m := range marks {
			d.PRs = append(d.PRs, model.PR{Repo: "acme/app", Number: i + 1, State: model.PROpen, HeadSHA: "c0ffee", CIDue: m})
		}
		require.NoError(t, store.Save(tenant.Set(t.Context(), who), d))
	}
	at := func(m int) *model.CIDue {
		return &model.CIDue{ID: bson.NewObjectID(), At: noon.Add(time.Duration(m) * time.Minute)}
	}
	save("alice", "DEMO-1", nil, at(0))
	save("bob", "DEMO-2", at(9))
	save("bob", "DEMO-3", at(10))         // too new
	save("bob", "DEMO-4", at(-1))         // too old
	save("bob", "DEMO-5", at(-1), at(10)) // no single one is in between
	save("bob", "DEMO-6", nil)

	var got []model.Delivery
	ops := mgtest.Profile(t, ses.Collection("x").Database(), "task_deliveries", func() {
		var err error
		got, err = store.CIDueAnywhere(t.Context(), noon, noon.Add(10*time.Minute))
		require.NoError(t, err)
	})
	mgtest.RequireIndex(t, ops, "prs.ciDue.at: 1")
	of := map[string]string{}
	for i := range got {
		of[got[i].TaskKey] = got[i].TenantID
	}
	assert.Equal(t, map[string]string{"DEMO-1": "alice", "DEMO-2": "bob"}, of)
}
