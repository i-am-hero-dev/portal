package handlers_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/handlers"
	handlermocks "iamhero.dev/internal/runner/handlers/mocks"
	"iamhero.dev/internal/runner/model"
)

// A lease that hands out secrets marks the run first, so the
// task's webhooks go out with ids only; the task's other runs say so too.
func TestLease_SecretsMarkTheRun(t *testing.T) {
	marker := handlermocks.NewSecretMarker(t)
	marker.EXPECT().MarkHadSecrets(anything, "alice", anything).RunAndReturn(func(_ context.Context, tenantID string, id bson.ObjectID) error {
		lastMem.setWhen(tenantID, id, bson.D{{Key: "hadSecrets", Value: true}}, func(*model.Run) bool { return true })
		return nil
	}).Once()
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) {
		h.SetSecrets(sealedSecrets(t))
		h.SetSecretMarker(marker)
	}}
	t.Cleanup(func() { runSetup = nil })
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	task := tasks.add("HERO-1")

	e.startTest(t, task)
	_, run := e.lease(t, tok)
	require.Equal(t, map[string]string{"API_KEY": "sealed-blob"}, run.Secrets)
	require.Len(t, lastMem.which(func(r *model.Run) bool { return r.TaskID == task.ID && r.HadSecrets }), 1)
}

// If the mark cannot be stored, the secrets are withheld (fail closed).
func TestLease_SecretsWithheldWhenTheMarkFails(t *testing.T) {
	marker := handlermocks.NewSecretMarker(t)
	marker.EXPECT().MarkHadSecrets(anything, "alice", anything).Return(errors.New("mongo down")).Once()
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) {
		h.SetSecrets(sealedSecrets(t))
		h.SetSecretMarker(marker)
	}}
	t.Cleanup(func() { runSetup = nil })
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	e.startTest(t, tasks.add("HERO-1"))
	_, run := e.lease(t, tok)
	require.Empty(t, run.Secrets)
}
