package publiclimit

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
)

// Notifier is told about every refused request. Implementations must be
// cheap and must throttle themselves: a flood is exactly when this is called
// thousands of times.
type Notifier interface {
	Refused(ctx context.Context, limiter, keyKind string)
}

// notifyEvery is the least gap between two owner mails about one limiter.
const notifyEvery = time.Hour

// Once says whether key was claimed for the first time within ttl.
type Once interface {
	Once(ctx context.Context, key string, ttl time.Duration) (first bool, err error)
}

// RedisOnce is Once on Redis SET NX: the throttle is shared by every hub
// replica and survives a restart.
type RedisOnce struct{ rdb *redis.Client }

// NewRedisOnce creates the throttle on rdb.
func NewRedisOnce(rdb *redis.Client) *RedisOnce { return &RedisOnce{rdb: rdb} }

var _ Once = (*RedisOnce)(nil)

// Once implements Once.
func (r *RedisOnce) Once(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	return r.rdb.SetNX(ctx, "pub:notified:"+key, 1, ttl).Result()
}

// MailNotifier mails the owner(s) that a limit fired, at most once an hour
// per limiter. The mail names the limiter and the key kind (user or ip),
// never an address, token or path: the hub log has the rest.
type MailNotifier struct {
	once  Once
	send  func(ctx context.Context, to, subject, body string) error
	to    []string
	log   *zap.Logger
	spawn func(func()) // go func() in production; inline in tests
}

// NewMailNotifier creates the notifier. send is the SMTP sender; to the
// owner addresses (the feedback admins).
func NewMailNotifier(once Once, send func(ctx context.Context, to, subject, body string) error, to []string, log *zap.Logger) *MailNotifier {
	return &MailNotifier{once: once, send: send, to: to, log: log, spawn: func(f func()) { go f() }}
}

var _ Notifier = (*MailNotifier)(nil)

// Refused implements Notifier. The throttle check and the mail run off the
// request path, under their own timeout.
func (n *MailNotifier) Refused(ctx context.Context, limiter, keyKind string) {
	detached := logctx.Detach(ctx) // before the goroutine: a request context is reused
	n.spawn(func() {
		ctx, cancel := context.WithTimeout(detached, 20*time.Second)
		defer cancel()
		first, err := n.once.Once(ctx, limiter, notifyEvery)
		if err != nil {
			logctx.L(ctx, n.log).Warn("rate limit notice throttle unavailable", zap.Error(err))
			return
		}
		if !first {
			return
		}
		subject := "iamhero: rate limit fired: " + limiter
		body := fmt.Sprintf("The limiter %q refused a request (key kind: %s).\n\n"+
			"Further refusals of this limiter are not mailed for an hour. "+
			"Search the hub log for \"rate limit refused\" to see how often it fires.\n", limiter, keyKind)
		for _, to := range n.to {
			if err := n.send(ctx, to, subject, body); err != nil {
				logctx.L(ctx, n.log).Warn("rate limit notice mail failed", zap.Error(err))
			}
		}
	})
}
