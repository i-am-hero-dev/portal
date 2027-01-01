package handlers_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/service"
	"iamhero.dev/internal/apitoken/testutil"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

// fixedProjects resolves "Work" to one project id.
type fixedProjects struct{ work bson.ObjectID }

func (f fixedProjects) ProjectIDsInAreas(_ context.Context, areas []string) ([]bson.ObjectID, error) {
	if len(areas) == 1 && areas[0] == "Work" {
		return []bson.ObjectID{f.work}, nil
	}
	return nil, nil
}

// An area-limited token gets an area scope with the resolved project ids;
// an unlimited token gets none.
func TestMiddleware_AreaScope(t *testing.T) {
	svc, err := service.New(testutil.NewMemStore(), zap.NewNop())
	require.NoError(t, err)
	work := bson.NewObjectID()
	app := fiber.New()
	app.Use(handlers.Middleware(svc, fixedProjects{work: work}))
	app.Get("/api/v1/tasks", func(c fiber.Ctx) error {
		s := areascope.From(c.Context())
		if s == nil {
			return c.SendString("all")
		}
		ids := make([]string, 0, len(s.ProjectIDs))
		for _, id := range s.ProjectIDs {
			ids = append(ids, id.Hex())
		}
		return c.SendString(strings.Join(s.Areas, ",") + "|" + strings.Join(ids, ","))
	})

	ctx := tenant.Set(context.Background(), "u1")
	_, scoped, err := svc.Create(ctx, &apitoken.CreateInput{Name: "work", Scopes: []string{"tasks:read"}, Areas: []string{" Work ", "Work"}})
	require.NoError(t, err)
	_, open, err := svc.Create(ctx, &apitoken.CreateInput{Name: "all", Scopes: []string{"tasks:read"}})
	require.NoError(t, err)

	code, body := call(t, app, http.MethodGet, "/api/v1/tasks", scoped)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "Work|"+work.Hex(), body, "areas trimmed and de-duplicated, ids resolved")

	_, body = call(t, app, http.MethodGet, "/api/v1/tasks", open)
	assert.Equal(t, "all", body)
}

func TestCreate_RejectsBadAreas(t *testing.T) {
	svc, err := service.New(testutil.NewMemStore(), zap.NewNop())
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")
	_, _, err = svc.Create(ctx, &apitoken.CreateInput{Name: "x", Scopes: []string{"tasks:read"}, Areas: []string{"  "}})
	assert.ErrorIs(t, err, apitoken.ErrInvalidArea)
}
