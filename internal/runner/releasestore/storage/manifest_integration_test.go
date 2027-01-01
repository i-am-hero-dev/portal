//go:build integration

package storage_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/releasestore"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

type fakeManifestSource struct {
	json  string
	reads int
}

func (s *fakeManifestSource) Get(context.Context, string) ([]byte, error) {
	s.reads++
	if s.json == "" {
		return nil, errors.New("object store unavailable")
	}
	return []byte(s.json), nil
}

type downloadURL struct{}

func (downloadURL) URL(_ context.Context, key, _ string, _ bool) (string, error) {
	return "https://objects.example/" + key, nil
}

func TestUpdates_UseStoredManifestWithoutObjectRead(t *testing.T) {
	ctx := context.Background()
	store := releasestore.New(dockermongo.OwnDatabase(t))
	updates := service.NewUpdates(downloadURL{}, store, zap.NewNop())
	require.Nil(t, updates.Latest(ctx, "linux/amd64"))

	source := &fakeManifestSource{json: `{"version":"aaaaaaa","files":{"linux/amd64":{"key":"first"}}}`}
	require.NoError(t, store.Refresh(ctx, source))
	require.Equal(t, "aaaaaaa", updates.Latest(ctx, "linux/amd64").Version)

	source.json = `{"version":"bbbbbbb","files":{"linux/amd64":{"key":"second"}}}`
	require.NoError(t, store.Refresh(ctx, source))
	source.json = ""
	for range 10 {
		require.Equal(t, "bbbbbbb", updates.Latest(ctx, "linux/amd64").Version)
		require.Equal(t, "bbbbbbb", updates.For(ctx, "linux/amd64", "aaaaaaa").Version)
	}
	require.Equal(t, 2, source.reads, "only refresh may fetch the manifest object")
	for _, broken := range []string{"", "{", `{"version":"ccccccc"}`} {
		source.json = broken
		require.Error(t, store.Refresh(ctx, source), broken)
		require.Equal(t, "bbbbbbb", updates.Latest(ctx, "linux/amd64").Version, "the last good copy stays")
	}
}
