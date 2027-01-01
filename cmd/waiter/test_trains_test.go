package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apps/config"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// It needs neither the database nor Temporal, and a typed nil would count as trains.
func TestNewTestTrains_SwitchedOff(t *testing.T) {
	trains, err := newTestTrains(t.Context(), nil, &config.Config{}, nil, nil)
	require.NoError(t, err)
	assert.True(t, trains == nil)
}

// The look runs as the system: the machines are those of the person who owns the job.
func TestNoTestMachine(t *testing.T) {
	ctx := tenant.Set(t.Context(), "acme")
	now, away := utc.Now(), errors.New("the database is away")
	long := now.Add(-48 * time.Hour)
	seen, fails := &now, error(nil)
	why := noTestMachine(func(got context.Context) ([]*runnermodel.Runner, error) {
		assert.Equal(t, mg.MustWithOwner(actor.WithOwner(ctx, "alice"), bson.D{}), mg.MustWithOwner(got, bson.D{}))
		return []*runnermodel.Runner{{Name: "laptop", LastSeenAt: seen, Status: runnermodel.Status{TestJobs: true}}}, fails
	})
	got, err := why(ctx, "alice")
	require.NoError(t, err)
	assert.Empty(t, got)
	seen = &long
	got, err = why(ctx, "alice")
	require.NoError(t, err)
	assert.Contains(t, got, "laptop")
	fails = away
	_, err = why(ctx, "alice")
	require.ErrorIs(t, err, away, "it gives up no job")
}
