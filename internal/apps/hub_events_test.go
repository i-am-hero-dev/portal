package apps

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/provider"
	"iamhero.dev/internal/event"
)

// A hub that has admin addresses but no SMTP is asked to mail them about a
// sign-up. It says in the log that mail is not set up, and goes on.
func TestEventRouter_AMailWithoutSMTPIsLogged(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	log := zap.New(core)
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	pub, err := event.NewWatermillPublisher(rdb, log)
	require.NoError(t, err)
	cfg := &config.Config{Feedback: config.FeedbackConfig{AdminEmailsCSV: "alice@example.com"}}
	app := fiber.New()

	maybeStartEventRouter(app, rdb, provider.NewSMTPSender(cfg.SMTP), nil, pub, log)
	t.Cleanup(func() { planFor(app, log).run(phaseStopIntake, phaseStopIntake) })
	mail := auth.NewAsyncEmailSender(pub, log)
	for range 2 { // the first one must not end the handling of mails
		require.NoError(t, mail.Send(context.Background(), cfg.Feedback.AdminEmails()[0], "new user", "<p>hi</p>"))
	}

	notSent := func() []observer.LoggedEntry { return logs.FilterMessageSnippet("mail is not set up").All() }
	require.Eventually(t, func() bool { return len(notSent()) == 2 }, 10*time.Second, 20*time.Millisecond)
	for _, e := range notSent() {
		assert.Equal(t, zap.WarnLevel, e.Level)
		assert.NotContains(t, e.ContextMap(), "to", "no address in the log")
		assert.NotEmpty(t, e.ContextMap()["toHash"])
	}
}
