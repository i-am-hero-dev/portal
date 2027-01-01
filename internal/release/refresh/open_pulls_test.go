package refresh_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestOpenPulls(t *testing.T) {
	shared := pull(1, "hero/DEMO-2", "a")
	one, two := recordOf("DEMO-1", shared), recordOf("DEMO-2", shared, pull(2, "hero/DEMO-2", "b")) // its key is in the title
	two.SetAutoMerge(&deliverymodel.AutoMerge{Repo: "acme/app", Number: 2, SHA: sha("b"), Outcome: deliverymodel.AutoMergeNotMerged, Reason: "conflicts with main"})
	s := newSite(t, records{delivery: []deliverymodel.Delivery{one, two}, verdicts: []*taskmodel.Comment{ok("DEMO-2", "b")}})
	got, err := s.svc.OpenPulls(alice(), project)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, []any{"DEMO-2", 1, ""}, []any{got[0].TaskKey, got[0].Number, got[0].Reviewed})
	assert.Equal(t, []any{"DEMO-2", 2, release.ReviewOK, "at the last look of iamhero: conflicts with main"}, []any{got[1].TaskKey, got[1].Number, got[1].Reviewed, got[1].Waits})

	mine, err := s.svc.PullsOf(alice(), &one)
	require.NoError(t, err)
	require.Len(t, mine, 1)
	mine, err = s.svc.PullsOf(alice(), nil)
	require.NoError(t, err)
	assert.Empty(t, mine)
}
