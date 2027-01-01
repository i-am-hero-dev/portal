package handlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/handlers"
	handlermocks "iamhero.dev/internal/runner/handlers/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/dockertool"
)

// askedStart is who the hub asked the repair service about.
type askedStart struct {
	tenantID string
	runID    bson.ObjectID
	runnerID bson.ObjectID
	epoch    int64
}

// repairStarts answers "ok" and keeps the last start in asked.
func repairStarts(t *testing.T, asked *askedStart) *handlermocks.RepairStarts {
	t.Helper()
	m := handlermocks.NewRepairStarts(t)
	m.EXPECT().Start(mock.Anything, "acme", mock.Anything, mock.Anything, int64(3)).
		RunAndReturn(func(_ context.Context, tenantID string, runID, runnerID bson.ObjectID, epoch int64) (string, error) {
			*asked = askedStart{tenantID, runID, runnerID, epoch}
			return "ok", nil
		}).Once()
	return m
}

// Tenant and runner come from the connection and the epoch from the lease header; what
// the body says about them counts for nothing. Without an epoch nothing is asked.
func TestRepairStart_IdentityFromTheConnection(t *testing.T) {
	me := &model.Runner{ID: bson.NewObjectID(), TenantID: "acme"}
	asked := &askedStart{}
	h := &handlers.Handler{}
	h.SetRepair(repairStarts(t, asked))
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		ctx := handlers.AsRunner(c.Context(), me)
		if c.Get(proto.LeaseHeader) != "" {
			ctx = proto.WithLeaseEpoch(ctx, 3)
		}
		c.SetContext(ctx)
		return c.Next()
	})
	h.RegisterRepairAPI(app)
	run := bson.NewObjectID()
	body := `{"tenantID":"bob","runnerID":"` + bson.NewObjectID().Hex() + `","epoch":9}`

	req := httptest.NewRequest(http.MethodPost, "/runs/"+run.Hex()+"/repair/start", strings.NewReader(body))
	req.Header.Set(proto.LeaseHeader, "3")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var out proto.RepairAnswer
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	assert.Equal(t, "ok", out.Answer)
	assert.Equal(t, askedStart{"acme", run, me.ID, 3}, *asked)

	*asked = askedStart{}
	resp, err = app.Test(httptest.NewRequest(http.MethodPost, "/runs/"+run.Hex()+"/repair/start", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	assert.NotEqual(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, askedStart{}, *asked, "no epoch, no ask")
}
