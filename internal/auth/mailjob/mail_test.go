package mailjob

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/temporaltest"
)

type capture struct {
	client.Client
	id string
}

//nolint:gocritic // ExecuteWorkflow implements the SDK signature.
func (c *capture) ExecuteWorkflow(_ context.Context, _ client.StartWorkflowOptions, _ interface{}, args ...interface{}) (client.WorkflowRun, error) {
	c.id = args[0].(string)
	return nil, nil
}

type rejectedMail struct{ attempts int }

func (s *rejectedMail) Send(context.Context, string, string, string) error {
	s.attempts++
	return errors.New("provider response about user@example.test")
}

func TestMagicLinkMailSealedAndRetriesEndInDurableFailure(t *testing.T) {
	srv := miniredis.RunT(t)
	const wait = time.Minute // a busy machine can be late with an answer; the default is 5 s
	cache := redis.NewClient(&redis.Options{Addr: srv.Addr(), DialTimeout: wait, ReadTimeout: wait, WriteTimeout: wait})
	t.Cleanup(func() { require.NoError(t, cache.Close()) })
	keys, err := crypto.NewKeyring("test", []byte(strings.Repeat("k", 32)), nil)
	require.NoError(t, err)
	tc := &capture{}
	sender := NewSender(cache, keys, tc, "test")
	require.NoError(t, sender.Send(context.Background(), "user@example.test", "Sign in", "test-login-link"))
	require.NotEmpty(t, tc.id)
	raw, err := srv.Get(mailKey(tc.id))
	require.NoError(t, err)
	require.NotContains(t, raw, "test-login-link")
	require.NotContains(t, raw, "user@example.test")
	remote := &rejectedMail{}
	d := delivery{cache: cache, keys: keys, smtp: remote, log: zap.NewNop()}
	env := temporaltest.NewEnv()
	env.RegisterActivityWithOptions(d.send, activity.RegisterOptions{Name: sendActivity})
	env.ExecuteWorkflow(deliver, tc.id)
	require.ErrorContains(t, env.GetWorkflowError(), "sign-in mail delivery failed")
	require.NotContains(t, env.GetWorkflowError().Error(), "user@example.test")
	require.Equal(t, 3, remote.attempts)
}
