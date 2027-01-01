package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/dockertool"
)

// Without them a runner leaves the rules in the first message, where the model
// does not find them in its cache.
func TestLeased_HasTheRulesOfAnOrchestrator(t *testing.T) {
	t.Parallel()
	for name, run := range map[string]*model.Run{
		"":          {},
		"the rules": {Orchestrator: &model.OrchestratorJob{Rules: "the rules", Prompt: "what woke it"}},
	} {
		app := fiber.New()
		app.Get("/", func(c fiber.Ctx) error { return c.JSON((&Handler{}).leased(c, run)) })
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/", http.NoBody), dockertool.RequestLimit)
		require.NoError(t, err)
		var got proto.Run
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&got))
		require.NoError(t, resp.Body.Close())
		assert.Equal(t, name, got.Rules)
		assert.Equal(t, name != "", got.Orchestrator)
	}
}

// Only the mark narrows the review, so the runner has to get it.
func TestLeased_SaysWhatIsOnlyAMeasurement(t *testing.T) {
	t.Parallel()
	for _, measure := range []bool{true, false} {
		run := &model.Run{CommitReview: &model.CommitReview{SHA: "1111111", Brief: "measure S3", Measure: measure}}
		app := fiber.New()
		app.Get("/", func(c fiber.Ctx) error { return c.JSON((&Handler{}).leased(c, run)) })
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/", http.NoBody), dockertool.RequestLimit)
		require.NoError(t, err)
		var got proto.Run
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&got))
		require.NoError(t, resp.Body.Close())
		assert.Equal(t, "measure S3", got.ReviewBrief)
		assert.Equal(t, measure, got.ReviewMeasure)
	}
}

// Without the mark the runner keeps a note that the default branch made wrong.
func TestLeased_SaysWhatIsANoteOfAMerge(t *testing.T) {
	t.Parallel()
	app := fiber.New()
	run := &model.Run{CommitReview: &model.CommitReview{SHA: "1111111", Brief: "start at the merge", BriefNote: true}}
	app.Get("/", func(c fiber.Ctx) error { return c.JSON((&Handler{}).leased(c, run)) })
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/", http.NoBody), dockertool.RequestLimit)
	require.NoError(t, err)
	var got proto.Run
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&got))
	require.NoError(t, resp.Body.Close())
	assert.True(t, got.ReviewBriefNote)
}

// A checker is told the round that the lease counted, a hosted review the one it was
// started with; a run without one sends none, as an older hub.
func TestLeased_TheReviewRound(t *testing.T) {
	t.Parallel()
	for want, run := range map[int]*model.Run{
		0: {},
		3: {ReviewRound: 3},
		2: {CommitReview: &model.CommitReview{Round: 2}},
	} {
		app := fiber.New()
		app.Get("/", func(c fiber.Ctx) error { return c.JSON((&Handler{}).leased(c, run)) })
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/", http.NoBody), dockertool.RequestLimit)
		require.NoError(t, err)
		body := map[string]any{}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		require.NoError(t, resp.Body.Close())
		if want == 0 {
			assert.NotContains(t, body, "reviewRound")
			continue
		}
		assert.EqualValues(t, want, body["reviewRound"])
	}
}
