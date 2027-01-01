package apps

import (
	"slices"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/pkg/mg"
)

// A hub that started while Temporal was down still listens for the events that mark
// epics: only the waiter needs Temporal, and an event not marked now is lost.
func TestWireReactions_EpicQAListensWithoutTemporal(t *testing.T) {
	streams := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { require.NoError(t, streams.Close()) })
	// The driver connects lazily: nothing here talks to MongoDB.
	client, err := mongo.Connect(options.Client().ApplyURI("mongodb://127.0.0.1:1"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Disconnect(t.Context())) })
	app := fiber.New()
	cfg := &config.Config{}
	cfg.EpicQA.On = true

	err = wireReactions(t.Context(), app, mg.NewSessionFromClient(client, "test"), nil, cfg, &runnerDeps{streams: streams}, nil, zap.NewNop())
	require.NoError(t, err, "the rest stays off without Temporal")
	p := planFor(app, zap.NewNop())
	names := make([]string, 0, len(p.steps))
	for _, s := range p.steps {
		names = append(names, s.name)
	}
	require.True(t, slices.Contains(names, "epic QA events"), names)
	for _, s := range p.steps {
		require.NoError(t, s.fn())
	}
}
