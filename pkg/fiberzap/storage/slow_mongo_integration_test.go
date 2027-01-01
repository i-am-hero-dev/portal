//go:build integration

package storage_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/fiberzap"
)

// The line of a slow request names the longest MongoDB command and its
// collection, as the real server reports it, and nothing of the query.
func TestNew_SlowRequestNamesTheSlowestMongoCommand(t *testing.T) {
	coll := dockermongo.PackageDatabase(t).Collection("lanterns")
	_, err := coll.InsertOne(context.Background(), bson.D{{Key: "title", Value: "private"}})
	require.NoError(t, err)
	core, logs := observer.New(zap.InfoLevel)
	app := fiber.New()
	app.Use(fiberzap.New(zap.New(core), nil))
	app.Get("/list", func(c fiber.Ctx) error {
		if c.Query("slow") != "" {
			time.Sleep(fiberzap.SlowRequest + 10*time.Millisecond)
		}
		return coll.FindOne(c.Context(), bson.D{{Key: "title", Value: "private"}}).Err()
	})
	for _, p := range []string{"/list?slow=1", "/list"} {
		_, err := app.Test(httptest.NewRequest("GET", p, nil), dockertool.RequestLimit)
		require.NoError(t, err)
	}
	slow := logs.All()[0].ContextMap()
	assert.Equal(t, "find lanterns", slow["mongo_slowest"])
	assert.Equal(t, slow["mongo"], slow["mongo_slowest_time"], "the only command")
	assert.Equal(t, slow["mongo"], slow["mongo_wait"])
	require.Len(t, slow["mongo_trace"], 1)
	assert.Regexp(t, `^find lanterns [0-9.]+\+[0-9.]+$`, slow["mongo_trace"].([]any)[0])
	assert.NotContains(t, slow, "mongo_trace_left")
	if fast := logs.All()[1]; fast.Message == "request" { // a busy machine may make it slow too
		assert.NotContains(t, fast.ContextMap(), "mongo_slowest")
		assert.NotContains(t, fast.ContextMap(), "mongo_trace")
	}
}
