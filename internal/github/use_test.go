package github

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/github/mocks"
)

func TestApp_SaysOnWhoseBehalfItActs(t *testing.T) {
	// The connection records what it was asked for and refuses it.
	var asked struct {
		use  *ghinstall.Use
		repo string
	}
	a, project := mocks.NewInstallations(t), bson.NewObjectID()
	a.EXPECT().MayUse(mock.Anything, int64(42), mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ int64, repo string, use *ghinstall.Use) error {
			asked.use, asked.repo = use, repo
			return ghinstall.ErrNotLent
		}).Times(4)
	b64, key := testKey(t)
	srv := fakeGitHub(t, key, new(map[string]any))
	t.Cleanup(srv.Close)
	app := tierFiles(t, srv, b64).App
	app.inst = a
	ctx := context.Background()

	_, err := MergeAPI{App: app}.Open(ctx, "team", project, "acme/portal")
	require.ErrorIs(t, err, automerge.ErrNoAccess, "a refusal is a verdict, not a retry")
	require.ErrorContains(t, err, "belongs to another member")
	require.Equal(t, &ghinstall.Use{TenantID: "team", ProjectID: project}, asked.use, "a merge is nobody's own action")
	require.Equal(t, "acme/portal", asked.repo)

	_, err = TierDiffAPI{App: app}.Open(ctx, "team", "acme/portal")
	require.ErrorIs(t, err, ghinstall.ErrNotLent)
	require.Equal(t, ghinstall.PolicyRead("team"), asked.use)
	_, err = TierFiles{App: app}.ReadTierFile(ctx, "team", "acme/portal", "")
	require.ErrorIs(t, err, ghinstall.ErrNotLent)
	require.Equal(t, ghinstall.PolicyRead("team"), asked.use)
	_, err = QuestionRules{App: app}.Read(ctx, "team", "acme/portal")
	require.ErrorIs(t, err, ghinstall.ErrNotLent)
	require.Equal(t, ghinstall.PolicyRead("team"), asked.use)
}

func TestTierDiff_ReadsWithAReadOnlyToken(t *testing.T) {
	b64, key := testKey(t)
	var sent map[string]any
	srv := fakeGitHub(t, key, &sent)
	t.Cleanup(srv.Close)
	_, err := TierDiffAPI{App: tierFiles(t, srv, b64).App}.Open(context.Background(), "alice", "acme/portal")
	require.NoError(t, err)
	require.Equal(t, map[string]any{"contents": "read", "pull_requests": "read"}, sent["permissions"])
}
