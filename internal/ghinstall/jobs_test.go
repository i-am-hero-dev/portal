package ghinstall

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/tenant"
)

type capturedWorkflow struct {
	client.Client
	in verificationInput
}

//nolint:gocritic // ExecuteWorkflow implements the SDK signature.
func (c *capturedWorkflow) ExecuteWorkflow(_ context.Context, _ client.StartWorkflowOptions, _ interface{}, args ...interface{}) (client.WorkflowRun, error) {
	c.in = args[0].(verificationInput)
	return nil, nil
}

type unownedInstallation struct{ called bool }

func (p *unownedInstallation) UserInstallations(_ context.Context, _ string) (string, []UserInstallation, error) {
	p.called = true
	return "person", []UserInstallation{{ID: 42, IsOwner: false}}, nil
}

type trackedBindings struct {
	Storage
	saves int
}

func (s *trackedBindings) Save(context.Context, *Installation) error {
	s.saves++
	return nil
}

func TestVerificationEnqueuesSealedCodeAndRefusesNonOwner(t *testing.T) {
	redisServer := miniredis.RunT(t)
	cache := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { require.NoError(t, cache.Close()) })
	keys, err := crypto.NewKeyring("test", []byte(strings.Repeat("k", 32)), nil)
	require.NoError(t, err)
	tc := &capturedWorkflow{}
	log := zap.NewNop()
	jobs := NewJobs(cache, keys, tc, "test", log)
	ctx := actor.WithPerson(tenant.Set(context.Background(), "tenant"), "person")
	id, err := jobs.Begin(ctx, 42, "one-use-code")
	require.NoError(t, err)
	require.Equal(t, id, tc.in.ID)
	require.EqualValues(t, 42, tc.in.InstallationID)
	ciphertext, err := redisServer.Get(tc.in.key() + ":code")
	require.NoError(t, err)
	require.NotContains(t, ciphertext, "one-use-code")
	pending, err := jobs.Status(ctx, id)
	require.NoError(t, err)
	require.Equal(t, verificationPending, pending.State)
	other := actor.WithPerson(tenant.Set(context.Background(), "tenant"), "other")
	_, err = jobs.Status(other, id)
	require.Error(t, err)

	remote := &unownedInstallation{}
	bindings := &trackedBindings{}
	svc, err := New(bindings, remote, lends{}, everybody{}, log)
	require.NoError(t, err)
	require.False(t, remote.called)
	require.NoError(t, jobs.verify(ctx, tc.in, svc))
	require.True(t, remote.called)
	require.False(t, redisServer.Exists(tc.in.key()+":code"))
	finished, err := jobs.Status(ctx, id)
	require.NoError(t, err)
	require.ErrorIs(t, finished.Err, ErrNotAdmin)
	require.Zero(t, bindings.saves)

	stuck, err := jobs.Begin(ctx, 42, "unused-code")
	require.NoError(t, err)
	redisServer.FastForward(verificationDeadline - time.Second)
	verifying, err := jobs.Status(ctx, stuck)
	require.NoError(t, err)
	require.Equal(t, verificationPending, verifying.State)
	redisServer.FastForward(time.Second)
	expired, err := jobs.Status(ctx, stuck)
	require.NoError(t, err)
	require.Equal(t, verificationFailed, expired.State)
}

// The worker has no signed-in person of its own: the connection must still be
// saved as the one's who started it in the browser.
func TestVerification_SavesTheConnectionAsWhoStartedIt(t *testing.T) {
	cache := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { require.NoError(t, cache.Close()) })
	keys, err := crypto.NewKeyring("test", []byte(strings.Repeat("k", 32)), nil)
	require.NoError(t, err)
	tc := &capturedWorkflow{}
	jobs := NewJobs(cache, keys, tc, "test", zap.NewNop())
	_, err = jobs.Begin(actor.WithPerson(tenant.Set(context.Background(), "team"), "bob"), 200, "alice")
	require.NoError(t, err)

	store := memStore{}
	svc, err := New(store, fakeAPI{}, lends{}, everybody{}, zap.NewNop())
	require.NoError(t, err)
	require.NoError(t, jobs.verify(context.Background(), tc.in, svc))
	require.Equal(t, "team", store[200].TenantID)
	require.Equal(t, "bob", store[200].OwnerID)
}
