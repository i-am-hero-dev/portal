package views

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

func render(t *testing.T, r *model.Run) string {
	t.Helper()
	var b strings.Builder
	require.NoError(t, RunsFragment(RunsData{TaskID: "t1", Runs: []*model.Run{r}}).Render(context.Background(), &b))
	return b.String()
}

func TestRunsLine_StepsOnSecondTry(t *testing.T) {
	now := utc.Now()
	r := &model.Run{ID: bson.NewObjectID(), State: model.RunRunning, Mode: "auto", Step: "agent · try 2 of 6", Steps: []model.RunStep{
		{Name: "agent", Try: 1, Status: model.StepOK, StartedAt: now, EndedAt: &now, Result: "exit 0"},
		{Name: "verify", Try: 1, Status: model.StepFailed, StartedAt: now, EndedAt: &now, Result: "5 error(s)"},
		{Name: "agent", Try: 2, Status: model.StepRunning, StartedAt: now},
	}}
	html := render(t, r)
	assert.Contains(t, html, `data-testid="run-steps"`)
	assert.Contains(t, html, "agent 1")
	assert.Contains(t, html, "verify 1")
	assert.Contains(t, html, "5 error(s)")
	assert.Equal(t, 1, strings.Count(html, `aria-current="step"`), "only the running pass is current")
	assert.NotContains(t, html, `data-testid="run-step"`, "the list replaces the text step")
}

func TestRunsLine_OldRunnerTextStep(t *testing.T) {
	r := &model.Run{ID: bson.NewObjectID(), State: model.RunRunning, Mode: "auto", Step: "verify · try 2"}
	html := render(t, r)
	assert.Contains(t, html, "verify · try 2")
	assert.NotContains(t, html, "run-steps")
}

func TestRunsLine_StepTextEscaped(t *testing.T) {
	r := &model.Run{ID: bson.NewObjectID(), State: model.RunRunning, Mode: "auto", Steps: []model.RunStep{
		{Name: "agent", Try: 1, Status: model.StepFailed, StartedAt: utc.Now(), Result: `<img src=x onerror=alert(1)><script>`},
	}}
	html := render(t, r)
	assert.NotContains(t, html, "<img src=x")
	assert.NotContains(t, html, "<script>")
}
