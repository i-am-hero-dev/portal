package handlers_test

import (
	"context"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/spend/handlers"
	"iamhero.dev/internal/spend/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

type tierOf struct{ names, gone []string }

func (v tierOf) TaskView(context.Context, *taskmodel.Task) (tasktier.TaskView, error) {
	return tasktier.TaskView{Effective: tasktier.Effective{Applies: true, Names: v.names, NotInSet: v.gone}}, nil
}

type estimates struct{ asked [][]string }

func (e *estimates) Estimates(_ context.Context, _ bson.ObjectID, tiers []string, _ int) ([]model.Estimate, error) {
	e.asked = append(e.asked, tiers)
	out := make([]model.Estimate, len(tiers))
	for i := range tiers {
		out[i] = model.Estimate{Tier: tiers[i], Known: 5, MedianUSD: 2}
	}
	return out, nil
}

func TestEstimateRow(t *testing.T) {
	get := func(task *taskmodel.Task, id string, v tierOf) (int, string, *estimates) {
		t.Helper()
		e := &estimates{}
		a := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.SendStatus(errx.HTTPStatus(err)) }})
		handlers.NewEstimate(oneTask{task}, v, e).RegisterRoutes(a)
		resp, err := a.Test(httptest.NewRequest("GET", "/tasks/"+id+"/estimate", nil), dockertool.RequestLimit)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, string(body), e
	}
	open := &taskmodel.Task{ID: bson.NewObjectID(), Status: taskmodel.StatusTodo}
	code, body, e := get(open, open.ID.Hex(), tierOf{names: []string{"fix", "gone"}, gone: []string{"gone"}})
	assert.Equal(t, 200, code)
	assert.Contains(t, body, "$2.00")
	assert.Equal(t, [][]string{{"fix"}}, e.asked, "a tier the set lost is no tier")

	done := &taskmodel.Task{ID: bson.NewObjectID(), Status: taskmodel.StatusDone}
	code, body, e = get(done, done.ID.Hex(), tierOf{names: []string{"fix"}})
	assert.Equal(t, 200, code)
	assert.Contains(t, body, " hidden", "a done task has its real spend")
	assert.Empty(t, e.asked)

	code, _, e = get(nil, bson.NewObjectID().Hex(), tierOf{names: []string{"fix"}})
	assert.Equal(t, 404, code)
	assert.Empty(t, e.asked, "out of reach: nothing is read")
}
