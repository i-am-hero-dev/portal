package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/gtd"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/dockertool"
)

// scopedTiers answers views for tasks and, like the tier service, the names in
// force for projects.
type scopedTiers struct {
	fakeTiers
	names   []string
	reading []bson.ObjectID
}

func (s scopedTiers) ProjectTierNames(context.Context, []bson.ObjectID) ([]string, []bson.ObjectID, error) {
	return s.names, s.reading, nil
}

// The names a tier filter may take come from the projects in scope: when the
// last task leaves the view (or a saved perspective matches nothing) a valid
// tier is still valid, and the row stays.
func TestTierIndex_NamesComeFromTheProjectsNotTheTasks(t *testing.T) {
	h := &Handler{tierViews: scopedTiers{fakeTiers: fakeTiers{}, names: []string{"fix", "contract"}}}
	snap := &gtd.Snapshot{Projects: []*projectmodel.Project{{ID: bson.NewObjectID()}}}
	ix, err := h.buildTierIndex(context.Background(), snap, nil, nil, nil)
	require.NoError(t, err)
	require.NoError(t, ix.validate("fix"))
	require.Error(t, ix.validate("nonsense"))
	assert.True(t, ix.any)
	chips := ix.tierChips("/all", gtd.Filter{Tier: "fix"}, nil)
	require.Len(t, chips, 2, "any and the active chip")
	assert.True(t, chips[1].Active)
}

// "unknown" is the filter's word: a set that carries it (an older set, before
// it was reserved) does not get a chip or a valid name of its own.
func TestTierIndex_UnknownIsNeverATierName(t *testing.T) {
	h := &Handler{tierViews: scopedTiers{fakeTiers: fakeTiers{}, names: []string{"unknown", "fix"}}}
	snap := &gtd.Snapshot{Projects: []*projectmodel.Project{{ID: bson.NewObjectID()}}}
	ix, err := h.buildTierIndex(context.Background(), snap)
	require.NoError(t, err)
	assert.Equal(t, []string{"fix"}, ix.names)
	require.NoError(t, ix.validate(tasktier.Unknown), "unknown stays the selector")
}

// A saved tier is applied only when the URL says nothing about it; "tier="
// (the "any" chip) clears it, and then every link keeps saying so.
func TestPerspectiveFilter_SaveOpenAny(t *testing.T) {
	saved := gtd.Filter{View: "all", Tier: "fix"}
	app := fiber.New()
	app.Get("/p", func(c fiber.Ctx) error { return c.JSON(perspectiveFilter(c, saved)) })
	got := func(url string) gtd.Filter {
		resp, err := app.Test(httptest.NewRequest("GET", url, nil), dockertool.RequestLimit)
		require.NoError(t, err)
		var f struct{ Tier string }
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&f))
		return gtd.Filter{Tier: f.Tier}
	}
	assert.Equal(t, "fix", got("/p").Tier, "open: the saved tier")
	assert.Equal(t, "", got("/p?tier=").Tier, "any: cleared")
	assert.Equal(t, "contract", got("/p?tier=contract").Tier)
	assert.Equal(t, "fix", got("/p?q=a").Tier, "a search keeps the saved tier")

	cleared := gtd.Filter{View: "all", TierExplicit: true}
	assert.Equal(t, map[string]string{"tier": ""}, hiddenParams(cleared), "links of a cleared page keep saying so")
	assert.Equal(t, "/perspectives/x?tier=", chipHref("/perspectives/x", cleared))
	assert.Empty(t, hiddenParams(gtd.Filter{View: "all"}), "no tier param on pages that never had one")
}
