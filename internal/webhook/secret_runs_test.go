package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
)

type fakeSecretRuns struct {
	had bool
	err error
}

func (f fakeSecretRuns) TaskHadSecrets(context.Context, string, bson.ObjectID) (bool, error) {
	return f.had, f.err
}

func encode(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}

// A task with a secret-bearing run goes out with ids only; others, and
// non-task events, unchanged; a failed lookup also sends ids only.
func TestPayloadFor_SecretRunTasksSendIdsOnly(t *testing.T) {
	id := bson.NewObjectID().Hex()
	task := json.RawMessage(`{"id":"` + id + `","key":"HERO-1","title":"leaked ghp_x","description":"sk-secret","status":"review"}`)
	s := &Service{log: zap.NewNop()}

	assert.JSONEq(t, string(task), encode(t, s.payloadFor(context.Background(), "u1", "task.updated", task)), "no checker wired")

	s.SetSecretRuns(fakeSecretRuns{})
	assert.JSONEq(t, string(task), encode(t, s.payloadFor(context.Background(), "u1", "task.updated", task)))

	for _, f := range []fakeSecretRuns{{had: true}, {err: errors.New("down")}} {
		s.SetSecretRuns(f)
		out := encode(t, s.payloadFor(context.Background(), "u1", "task.completed", task))
		assert.NotContains(t, out, "leaked")
		assert.NotContains(t, out, "sk-secret")
		assert.Contains(t, out, `"key":"HERO-1"`)
		assert.Contains(t, out, `"redacted"`)
	}

	thought := json.RawMessage(`{"id":"` + id + `","text":"x"}`)
	assert.JSONEq(t, string(thought), encode(t, s.payloadFor(context.Background(), "u1", "thought.created", thought)))
}

// HERO-290: an unreadable task event fails closed (no raw data out).
func TestPayloadFor_UnreadableTaskEventIsRedacted(t *testing.T) {
	s := &Service{log: zap.NewNop()}
	s.SetSecretRuns(fakeSecretRuns{})
	out := encode(t, s.payloadFor(context.Background(), "u1", "task.updated", json.RawMessage(`"not an object with a secret sk-live-123"`)))
	assert.NotContains(t, out, "sk-live-123")
	assert.Contains(t, out, "redacted")
	out = encode(t, s.payloadFor(context.Background(), "u1", "task.updated", json.RawMessage(`{"id":"nope","title":"sk-live-123"}`)))
	assert.NotContains(t, out, "sk-live-123")
}

// HERO-290: a task made by a secret-bearing run goes out ids-only on every
// task event, even though no run of its own had secrets.
func TestPayloadFor_SecretTaintedTask(t *testing.T) {
	s := &Service{log: zap.NewNop()}
	s.SetSecretRuns(fakeSecretRuns{})
	id := bson.NewObjectID().Hex()
	data := json.RawMessage(`{"id":"` + id + `","key":"HERO-9","title":"token sk-live-123","secretTaint":true}`)
	for _, ev := range []string{"task.created", "task.updated"} {
		out := encode(t, s.payloadFor(context.Background(), "u1", ev, data))
		assert.NotContains(t, out, "sk-live-123", ev)
		assert.Contains(t, out, "HERO-9", ev)
	}
}
