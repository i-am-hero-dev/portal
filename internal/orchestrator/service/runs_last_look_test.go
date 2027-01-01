package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// A read that fails at the last look is no refusal, and still no run was stored.
func TestStartExecutor_AFailedLastLookLeavesNoRun(t *testing.T) {
	w, r := switchedOn(t)
	broken := errors.New("no primary")
	r.lastCheck = func(may func(context.Context) error) error { return may(w.ctx) }

	_, err := w.svc.StartExecutor(w.ctx, w.tasks["DEMO-2"], func(context.Context) error { return broken })

	require.ErrorIs(t, err, broken)
	require.Len(t, w.wrote.added, 1)
	assert.Equal(t, []bson.ObjectID{w.wrote.added[0].RunID}, w.wrote.dropped)
}
