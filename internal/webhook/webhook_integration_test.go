//go:build integration

package webhook

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"iamhero.dev/pkg/utc"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/inbox"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/thought"
	thoughtmocks "iamhero.dev/internal/thought/mocks"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

const testKey = "0123456789abcdef0123456789abcdef"

func newIntegrationService(t *testing.T, thoughts thought.Service) *Service {
	t.Helper()
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_webhooks")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := NewStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	in, err := inbox.New(thoughts, taskmocks.NewService(t), zap.NewNop())
	require.NoError(t, err)
	keys, err := crypto.NewKeyring("k1", []byte(testKey), nil)
	require.NoError(t, err)
	svc, err := New(store, keys, in, zap.NewNop())
	require.NoError(t, err)
	svc.backoff = []time.Duration{time.Millisecond}
	return svc
}

func TestDispatch_SignedDeliveryAndRetry(t *testing.T) {
	type got struct {
		sig, event string
		body       []byte
	}
	calls := make(chan got, 4)
	var attempts atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls <- got{sig: r.Header.Get("X-Iamhero-Signature"), event: r.Header.Get("X-Iamhero-Event"), body: b}
		if attempts.Add(1) == 1 { // first attempt fails, the retry succeeds
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	svc := newIntegrationService(t, thoughtmocks.NewService(t))
	svc.http = srv.Client() // the safe client refuses 127.0.0.1 by design
	ctx := tenant.Set(context.Background(), "u1")
	sub, secret, err := svc.CreateSubscription(ctx, "agent", "https://hooks.example.com/x", []string{"task.completed"})
	require.NoError(t, err)
	_, err = svc.store.subs.UpdateOne(ctx, bson.D{{Key: "_id", Value: sub.ID}}, bson.D{{Key: "$set", Value: bson.D{{Key: "url", Value: srv.URL}}}})
	require.NoError(t, err)

	data, _ := json.Marshal(map[string]string{"key": "HERO-1"})
	require.NoError(t, svc.Dispatch(context.Background(), &eventmodel.Event{EventID: "e1", EventType: "task.completed", TenantID: "u1", Timestamp: time.Now(), Data: data}))
	require.NoError(t, svc.Dispatch(context.Background(), &eventmodel.Event{EventID: "e2", EventType: "task.created", TenantID: "u1", Data: data}), "not subscribed")
	require.NoError(t, svc.Dispatch(context.Background(), &eventmodel.Event{EventID: "e3", EventType: "task.completed", TenantID: "u2", Data: data}), "other tenant")

	first, second := <-calls, <-calls
	assert.Len(t, calls, 0, "only the subscribed event of this tenant was sent")
	assert.Equal(t, "task.completed", second.event)
	assert.Equal(t, Sign(secret, second.body), second.sig, "receiver can verify")
	assert.Equal(t, first.body, second.body, "retry resends the same body")
	var env Envelope
	require.NoError(t, json.Unmarshal(second.body, &env))
	assert.Equal(t, "e1", env.ID)

	subs, err := svc.ListSubscriptions(ctx)
	require.NoError(t, err)
	assert.Equal(t, "delivered task.completed", subs[0].LastStatus)
	assert.Equal(t, 0, subs[0].FailCount)
}

func TestReceive_CapturesIntoOwnersInbox(t *testing.T) {
	thoughts := thoughtmocks.NewService(t)
	thoughts.EXPECT().Create(mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "u1" }),
		mock.MatchedBy(func(in *thought.CreateInput) bool {
			return in.Content == "Bug\ncrash" && in.Source == thoughtmodel.SourceWebhook
		}),
	).Return(&thoughtmodel.Thought{}, nil)
	svc := newIntegrationService(t, thoughts)
	_, token, secret, err := svc.CreateHook(tenant.Set(context.Background(), "u1"), "forms")
	require.NoError(t, err)
	body := []byte(`{"title":"Bug","body":"crash"}`)

	// Only the timestamped scheme is accepted.
	ts := strconv.FormatInt(utc.Now().Unix(), 10)
	require.NoError(t, svc.Receive(context.Background(), token, body, "application/json", SignTimestamped(secret, ts, body), ts))
	require.ErrorIs(t, svc.Receive(context.Background(), "ihk_wrong", []byte("x"), "text/plain", "", ""), ErrBadHook)
	require.ErrorIs(t, svc.Receive(context.Background(), "nope", []byte("x"), "text/plain", "", ""), ErrBadHook)
	hooks, err := svc.ListHooks(tenant.Set(context.Background(), "u1"))
	require.NoError(t, err)
	require.NotNil(t, hooks[0].LastUsedAt)
}

// An unsigned, wrongly signed or tampered post must create nothing: the
// thoughts mock has no expectations, so any Create call fails the test.
func TestReceive_RejectsBadSignature(t *testing.T) {
	svc := newIntegrationService(t, thoughtmocks.NewService(t))
	_, token, secret, err := svc.CreateHook(tenant.Set(context.Background(), "u1"), "forms")
	require.NoError(t, err)
	body := []byte("buy milk")

	ts := strconv.FormatInt(utc.Now().Unix(), 10)
	for name, sig := range map[string]string{
		"missing":       "",
		"wrong secret":  SignTimestamped("whsec_other", ts, body),
		"tampered body": SignTimestamped(secret, ts, []byte("buy beer")),
		"garbage":       "sha256=zz",
	} {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, svc.Receive(context.Background(), token, body, "text/plain", sig, ts), ErrBadSignature)
		})
	}
}

// Hooks created before signing existed have no secret and reject every post.
func TestReceive_LegacyHookWithoutSecretRejected(t *testing.T) {
	svc := newIntegrationService(t, thoughtmocks.NewService(t))
	ctx := tenant.Set(context.Background(), "u1")
	token := "ihk_legacy"
	require.NoError(t, svc.store.CreateHook(ctx, &InboundHook{TenantID: "u1", Name: "old", TokenHash: hashToken(token)}))

	require.ErrorIs(t, svc.Receive(context.Background(), token, []byte("x"), "text/plain", Sign("", []byte("x")), ""), ErrBadSignature)
}
