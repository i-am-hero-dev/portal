package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// A look with an older list may not move the entry to another run.
func TestEndBuild_KeepsTheRunThatWasSeen(t *testing.T) {
	id, at := bson.NewObjectID(), time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	d := &Delivery{Builds: []HandBuild{{ID: id, State: BuildRequested}}}
	require.NoError(t, d.RunBuild(id, 2))

	assert.ErrorIs(t, d.EndBuild(id, 3, "success", at), ErrGone)
	require.NoError(t, d.EndBuild(id, 2, "failure", at))
	assert.Equal(t, int64(2), d.Builds[0].NewRun)
}
