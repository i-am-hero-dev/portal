//go:build integration

package handlers_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/model"
)

type fakeSecrets struct{}

func (fakeSecrets) SealedFor(context.Context, *model.Runner, bson.ObjectID) (map[string]string, error) {
	return map[string]string{"API_KEY": "sealed-blob"}, nil
}

type failMark struct{}

func (failMark) MarkHadSecrets(context.Context, string, bson.ObjectID) error {
	return errors.New("mongo down")
}

// A lease that hands out secrets marks the run first (HERO-267), so the
// task's webhooks go out with ids only; the task's other runs say so too.
func TestLease_SecretsMarkTheRun(t *testing.T) {
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) {
		h.SetSecrets(fakeSecrets{})
		h.SetSecretMarker(lastRuns) // set by runEnv before the handler is built
	}}
	t.Cleanup(func() { runSetup = nil })
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	task := tasks.add("HERO-1")

	e.startTest(t, task)
	_, run := e.lease(t, tok)
	require.Equal(t, map[string]string{"API_KEY": "sealed-blob"}, run.Secrets)
	had, err := lastRuns.TaskHadSecrets(context.Background(), "alice", task.ID)
	require.NoError(t, err)
	require.True(t, had)
	had, err = lastRuns.TaskHadSecrets(context.Background(), "bob", task.ID)
	require.NoError(t, err)
	require.False(t, had, "tenant scoped")
}

// If the mark cannot be stored, the secrets are withheld (fail closed).
func TestLease_SecretsWithheldWhenTheMarkFails(t *testing.T) {
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) {
		h.SetSecrets(fakeSecrets{})
		h.SetSecretMarker(failMark{})
	}}
	t.Cleanup(func() { runSetup = nil })
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	e.startTest(t, tasks.add("HERO-1"))
	_, run := e.lease(t, tok)
	require.Empty(t, run.Secrets)
}
