//go:build integration

package storage_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/repofile/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// oneFile is a GitHub with one plain file, and the number of reads.
func oneFile(t *testing.T) (*mocks.GitHub, *int) {
	t.Helper()
	gh, asked := mocks.NewGitHub(t), new(int)
	gh.EXPECT().ReadAt(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(context.Context, *ghinstall.Use, string, string, string) (*repofile.Read, error) {
			*asked++
			return &repofile.Read{SHA: strings.Repeat("a", 40), Blob: "b1", Data: []byte("plain")}, nil
		}).Maybe()
	return gh, asked
}

// A drop released the bytes and failed before the files of the links were deleted.
// The link was added again before the next try: its file has no bytes, so it is no
// answer, and the link is read again. A copy that is whole is left alone.
func TestSync_ReadsAgainWhatAFailedDropLeft(t *testing.T) {
	s, ses := newStore(t)
	ctx, id := tenant.Set(context.Background(), "alice"), bson.NewObjectID()
	at := func(path string) model.Link {
		return model.Link{Kind: model.LinkFile, URL: "https://github.com/acme/app/blob/" + strings.Repeat("a", 40) + "/" + path}
	}
	tk := &model.Task{ID: id, TenantID: "alice", ProjectID: bson.NewObjectID(), Links: []model.Link{at("a.txt"), at("b.txt")}}
	gh, asked := oneFile(t)
	a := &repofile.Activity{
		GitHub: gh, Tasks: liveTask(t, tk), Files: s, Log: zap.NewNop(),
		Repos: func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/app"}, nil },
	}
	in := repofile.Input{TenantID: "alice", TaskID: id.Hex()}
	require.NoError(t, a.Sync(ctx, in))
	require.NoError(t, a.Sync(ctx, in))
	require.Equal(t, 2, *asked)

	blobs, gone := ses.Collection("repoFileBlobs"), model.FileKeys(tk.Links)[0]
	for name, stop := range map[string]func() error{
		"another link uses the bytes": func() error {
			_, err := blobs.UpdateMany(ctx, bson.D{}, bson.D{{Key: "$pull", Value: bson.D{{Key: "uses", Value: bson.D{{Key: "link", Value: gone}}}}}})
			return err
		},
		"the bytes are gone": func() error { _, err := blobs.DeleteMany(ctx, bson.D{}); return err },
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, stop())
			*asked = 0
			require.NoError(t, a.Sync(ctx, in))
			assert.Positive(t, *asked)
			data, err := s.Bytes(ctx, "b1")
			require.NoError(t, err)
			assert.Equal(t, "plain", string(data))
			*asked = 0
			require.NoError(t, a.Sync(ctx, in))
			assert.Zero(t, *asked, "read once")
			tk.Links = tk.Links[:1] // the other link goes, the bytes stay
			require.NoError(t, a.Sync(ctx, in))
			_, err = s.Bytes(ctx, "b1")
			require.NoError(t, err, "the link that was read again holds them")
			tk.Links = []model.Link{at("a.txt"), at("b.txt")}
			require.NoError(t, a.Sync(ctx, in))
		})
	}
}
