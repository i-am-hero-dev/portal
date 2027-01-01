package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

func TestResolveChecks_Scenarios(t *testing.T) {
	build := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-12", Scenarios: []model.Scenario{{ID: "S1"}, {ID: "S2"}}}
	reads := 0
	s := checksRig(&reads, build)
	link := func(ids ...string) []model.Link {
		out, err := model.NormalizeLinks([]model.Link{{Kind: model.LinkChecks, URL: "DEMO-12", Scenarios: ids}})
		require.NoError(t, err)
		return out
	}
	old := link(" s1", "S1", "S2")
	require.NoError(t, s.resolveChecks(testCtx(), bson.NewObjectID(), nil, old))
	check := &model.Task{Links: old}
	assert.Equal(t, []string{"S1", "S2"}, check.CheckedScenarios(build.ID))
	assert.Empty(t, check.CheckedScenarios(bson.NewObjectID()))
	requireValidation(t, s.resolveChecks(testCtx(), bson.NewObjectID(), nil, link("S12")))

	reads = 0
	require.NoError(t, s.resolveChecks(testCtx(), bson.NewObjectID(), old, link("S2")))
	assert.Zero(t, reads, "a stored link is not looked up again")
	requireValidation(t, s.resolveChecks(testCtx(), bson.NewObjectID(), old, link("S2", "S3")))

	for _, bad := range []model.Link{
		{Kind: model.LinkChecks, URL: "DEMO-12", Scenarios: []string{""}},
		{Kind: model.LinkChecks, URL: "DEMO-12", Scenarios: []string{"S0"}},
		{Kind: model.LinkChecks, URL: "DEMO-12", Scenarios: []string{"S1 S2"}},
		{Kind: "doc", URL: "https://example.com/a", Scenarios: []string{"S1"}},
	} {
		_, err := model.NormalizeLinks([]model.Link{bad})
		requireValidation(t, err)
	}
}
