package tiercalib

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/evals"
	projmodel "iamhero.dev/internal/project/model"
)

type fakeProjects map[string]*projmodel.Project

func (f fakeProjects) GetByID(_ context.Context, id string) (*projmodel.Project, error) {
	return f[id], nil
}

const labelJSON = `{"project_key":"HERO","labels":[
 {"task_key":"HERO-1","tier":"fix","source":"owner"},
 {"task_key":"HERO-2","tier":"infra","source":"model"},
 {"task_key":"HERO-3","tier":"","source":"owner"}]}`

// The labels belong to the owner's tenant's project HERO: another tenant's
// project with the same key, and another project of the owner's, get none.
func TestFileLabels_OnlyTheOwnersTenantAndProjectKey(t *testing.T) {
	own, other, otherTenant := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	fl, err := NewFileLabels([]byte(labelJSON), "t-owner", fakeProjects{
		own.Hex():         {TenantID: "t-owner", Key: "HERO"},
		other.Hex():       {TenantID: "t-owner", Key: "OTHER"},
		otherTenant.Hex(): {TenantID: "t-stranger", Key: "HERO"},
	})
	require.NoError(t, err)

	got, err := fl.ForProject(context.Background(), own)
	require.NoError(t, err)
	assert.Equal(t, []Label{{TaskKey: "HERO-1", Tier: "fix"}}, got, "only owner-given, complete labels")
	for _, id := range []bson.ObjectID{other, otherTenant} {
		got, err = fl.ForProject(context.Background(), id)
		require.NoError(t, err)
		assert.Empty(t, got)
	}
}

func TestFileLabels_NoTenantIsRefused(t *testing.T) {
	_, err := NewFileLabels([]byte(labelJSON), "", fakeProjects{})
	require.Error(t, err)
}

// The committed file parses and holds only owner labels of known tiers.
func TestFileLabels_CommittedFileParses(t *testing.T) {
	fl, err := NewFileLabels(evals.TierLabels, "t", fakeProjects{})
	require.NoError(t, err)
	// Every entry of the file must survive parsing: a dropped entry means a
	// label with a wrong source, an empty key or an empty tier. The count is
	// read from the file, because the public tree ships an empty set.
	var raw struct {
		Labels []json.RawMessage `json:"labels"`
	}
	require.NoError(t, json.Unmarshal(evals.TierLabels, &raw))
	assert.Len(t, fl.All(), len(raw.Labels))
}
