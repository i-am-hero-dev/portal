package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

// A runner starts and a job is tried again: what lies under the data folder stays.
func TestResolutions_DeletesOnlyItsOwnTempFolder(t *testing.T) {
	origin, checkout := github(t)
	commitFile(t, origin, "a.txt", "a\n", "a")
	run(t, checkout, "fetch", "-q", "origin")
	l := newLoop(t, nil)
	l.Work = newWorkspace(t, checkout)
	temp := t.TempDir()
	id := bson.NewObjectID().Hex()
	under := filepath.Join(l.Cfg.DataDir, "resolutions")
	kept := []string{
		filepath.Join(under, "notes.txt"),
		filepath.Join(under, id, "clone", "edit.txt"),
		filepath.Join(under, "job-of-the-owner", "edit.txt"),
		filepath.Join(temp, "iamhero-resolution-of-another", "clone", "edit.txt"),
	}
	for _, p := range kept {
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
	}
	t.Setenv("TMPDIR", temp)

	hub := mocks.NewResolutionHub(t)
	hub.EXPECT().LeaseResolution(mock.Anything).Return(nil, ErrRevoked).Once()
	l.Hub = struct {
		*mocks.Transport
		*mocks.ResolutionHub
	}{mocks.NewTransport(t), hub}
	l.resolutions(t.Context()) // another runner starts here
	resolve := func(sha string) string {
		return l.resolve(context.Background(), &proto.ResolutionJob{ID: id, Lease: 1, Repo: "alice/portal", SHA: sha}).Outcome
	}
	assert.Equal(t, proto.ResolutionUnavailable, resolve("0123456789012345678901234567890123456789"), "a failed clone")
	assert.Equal(t, proto.ResolutionPatch, resolve(run(t, origin, "rev-parse", "HEAD")), "a clone that worked")

	for _, p := range kept {
		assert.FileExists(t, p)
	}
	entries, err := os.ReadDir(temp)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "only the folder of another is left")
}
