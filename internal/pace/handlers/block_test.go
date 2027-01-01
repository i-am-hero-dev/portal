package handlers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/pace"
	"iamhero.dev/internal/pace/model"
	"iamhero.dev/internal/pace/service"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/dockertool"
)

type oneProject struct{ p *projectmodel.Project }

func (o oneProject) GetByID(context.Context, string) (*projectmodel.Project, error) { return o.p, nil }

type stored struct {
	row *model.Row
	err error
}

func (s stored) Latest(context.Context, bson.ObjectID) (*model.Row, error) { return s.row, s.err }

func TestBlock_ReadsThroughTheService(t *testing.T) {
	p := &projectmodel.Project{ID: bson.NewObjectID()}
	for name, c := range map[string]struct {
		rows   stored
		status int
		says   string
	}{
		"counted":     {stored{row: &model.Row{This: model.Week{Done: 51, Repairs: 26, Enough: true}}}, http.StatusOK, "over 50 %"},
		"not counted": {stored{err: pace.ErrNotCounted}, http.StatusOK, "not counted yet"},
		"failed":      {stored{err: errors.New("down")}, http.StatusInternalServerError, "down"},
	} {
		app := fiber.New()
		NewBlock(oneProject{p}, service.NewReader(c.rows)).RegisterRoutes(app)
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/projects/"+p.ID.Hex()+"/pace", http.NoBody), dockertool.RequestLimit)
		require.NoError(t, err, name)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err, name)
		require.NoError(t, resp.Body.Close(), name)
		assert.Equal(t, c.status, resp.StatusCode, name)
		assert.Contains(t, string(body), c.says, name)
	}
}
