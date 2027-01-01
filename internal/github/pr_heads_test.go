package github

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
)

func TestPRHeadsAPI_ReadsWithATokenThatOnlyReads(t *testing.T) {
	var asked map[string]any
	var merged map[string]string
	b64, _ := testKey(t)
	api := PRHeadsAPI{App: mergeAPI(t, mergeServerWithKey(t, b64, &asked, &merged, http.StatusOK), b64).App}

	live, err := api.Head(t.Context(), "alice", "acme/portal", 7)
	require.NoError(t, err)
	require.Equal(t, deliverymodel.Live{SHA: mergeSHA, State: deliverymodel.PROpen}, live, "it goes into the default branch")
	require.Equal(t, map[string]any{"contents": "read", "pull_requests": "read"}, asked["permissions"])

	live, err = api.Head(t.Context(), "alice", "acme/portal", 8)
	require.NoError(t, err)
	require.Equal(t, deliverymodel.Live{SHA: mergeSHA, State: deliverymodel.PRMerged, Base: "next"}, live)
	pull, err := api.Pull(t.Context(), "alice", "acme/portal", 8)
	require.NoError(t, err)
	require.Equal(t, "c0ffee", pull.Merge)
	require.Equal(t, 3, pull.Commits)

	_, err = api.Head(t.Context(), "mallory", "acme/portal", 7)
	require.ErrorIs(t, err, delivery.ErrNoAccess, "the installation is not theirs")
}

func TestBaseOf_TheDefaultBranchHasNoName(t *testing.T) {
	require.Empty(t, deliverymodel.BaseOf("main", "main"))
	require.Empty(t, deliverymodel.BaseOf("main", ""))
	require.Equal(t, "next", deliverymodel.BaseOf("next", "main"))
}
