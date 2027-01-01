package views

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// The run line offers only what a person can use: no dummy test run, and
// on a task tagged for the read-only check the button says what happens
// (Review) and an ended review run is not offered for take-over.
func TestRunsFragment_Buttons(t *testing.T) {
	ended := &model.Run{ID: bson.NewObjectID(), Mode: model.ModeAuto, State: model.RunCleaned, SessionID: "s1", Repos: []string{"o/r"}, RunnerName: "studio"}
	render := func(d RunsData) string {
		var buf bytes.Buffer
		require.NoError(t, RunsFragment(d).Render(context.Background(), &buf))
		return buf.String()
	}
	work := render(RunsData{TaskID: "t", ForAgent: true, Runs: []*model.Run{ended}, Now: utc.Now()})
	require.NotContains(t, work, "Run (test)")
	require.Contains(t, work, "Run agent")
	require.Contains(t, work, `id="task-runs-takeover"`, "an agent run that made changes can be continued")

	check := render(RunsData{TaskID: "t", ForAgent: true, Check: true, Runs: []*model.Run{ended}, Now: utc.Now()})
	require.Contains(t, check, "Run check")
	require.NotContains(t, check, "Run agent")
	require.NotContains(t, check, `id="task-runs-takeover"`, "a review run has nothing to continue")

	// Every button is explained in the help sheet the "?" opens.
	require.Contains(t, work, `data-dialog-open="help-runs"`)
	require.Contains(t, work, "and a PR", "auto is explained")
	require.Contains(t, check, "pushes nothing", "the check is explained")
	require.NotContains(t, check, "<b>Run agent</b>")
}

// A task that cannot be run says why in one line instead of showing nothing,
// and keeps a listener so adding the agent tag brings the buttons.
func TestRunsFragment_NoAgentTagSaysWhy(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, RunsFragment(RunsData{TaskID: bson.NewObjectID().Hex(), Now: utc.Now()}).Render(context.Background(), &buf))
	out := buf.String()
	require.Contains(t, out, `data-testid="runs-why"`)
	require.Contains(t, out, `add the tag "agent"`)
	require.Contains(t, out, `hx-trigger="run-changed-`)
	require.NotContains(t, out, "gtd-changed from:body")
	require.NotContains(t, out, `id="task-runs-auto"`)

	buf.Reset()
	require.NoError(t, RunsFragment(RunsData{TaskID: bson.NewObjectID().Hex(), ForAgent: true, Now: utc.Now()}).Render(context.Background(), &buf))
	require.NotContains(t, buf.String(), `data-testid="runs-why"`)
}
