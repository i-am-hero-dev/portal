package views

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// HERO-171: the project's run defaults offer the auto-merge opt-in, unticked,
// with a line that says what it does; a saved row says when it is on.
func TestDefaultsPanel_AutoMergeOptIn(t *testing.T) {
	var buf bytes.Buffer
	d := PageData{ProjectKeys: []string{"HERO", "NEW"}, DefaultsProject: "NEW", Defaults: []*model.RunDefault{{ProjectKey: "HERO", AutoMerge: true}, {ProjectKey: "OTHER"}}}
	require.NoError(t, defaultsPanel(d).Render(context.Background(), &buf))
	html := buf.String()

	require.Contains(t, html, `name="automerge"`)
	require.Contains(t, html, `<label for="df-automerge" class="self-start pt-3">merge</label>`)
	require.NotRegexp(t, `name="automerge"[^>]*checked`, html, "never ticked for a project without defaults")
	require.Contains(t, html, "squash-merges a PR opened by an agent run of this project once all its checks pass")
	require.Contains(t, html, "Off by default.")
	require.Contains(t, html, "repo none: the only repo, else scratch · auto-merge on", "the row with the flag says so")
	require.Equal(t, 1, bytes.Count(buf.Bytes(), []byte("auto-merge on")), "a row without the flag stays silent")
}

// HERO-276: the form shows the picked project's saved values, so saving one
// changed field keeps the rest (auto-merge stays on).
func TestDefaultsPanel_FormShowsTheProjectsSavedValues(t *testing.T) {
	rn := &model.Runner{ID: bson.NewObjectID(), Name: "studio"}
	other := &model.Runner{ID: bson.NewObjectID(), Name: "laptop"}
	d := PageData{
		ProjectKeys: []string{"HERO", "NEW"}, DefaultsProject: "HERO", Runners: []*model.Runner{other, rn},
		ProjectRepos: map[string][]string{"HERO": {"tggo/iamhero.dev"}},
		Defaults:     []*model.RunDefault{{ProjectKey: "HERO", Mode: model.ModeAuto, RunnerID: &rn.ID, DefaultRepo: "tggo/iamhero.dev", AutoMerge: true, RequiredChecks: []string{"test", "lint"}}},
	}
	var buf bytes.Buffer
	require.NoError(t, defaultsPanel(d).Render(context.Background(), &buf))
	html := buf.String()
	require.Contains(t, html, `<option value="HERO" selected>`)
	require.Contains(t, html, `<option value="auto" selected>`)
	require.Contains(t, html, `<option value="`+rn.ID.Hex()+`" selected>studio`)
	require.NotContains(t, html, `<option value="`+other.ID.Hex()+`" selected>`)
	require.Contains(t, html, `<option value="tggo/iamhero.dev" selected>`)
	require.Regexp(t, `name="automerge" checked`, html)
	require.Contains(t, html, `value="test, lint"`)
	require.Contains(t, html, `hx-get="/settings/runners/panel" hx-trigger="change" hx-target="#run-defaults" hx-select="#run-defaults"`, "picking another project refills the form")

	// An unknown project in the query falls back to the first: nothing is echoed.
	d.DefaultsProject = `"><script>`
	buf.Reset()
	require.NoError(t, defaultsPanel(d).Render(context.Background(), &buf))
	require.NotContains(t, buf.String(), "<script>")
	require.Contains(t, buf.String(), `<option value="HERO" selected>`)
}

// The pipeline select lists the built-in pipeline and what paired machines
// announce, keeps a saved one nobody announces any more, and the row names it.
func TestDefaultsPanel_PipelineSelect(t *testing.T) {
	rn := &model.Runner{ID: bson.NewObjectID(), Name: "studio", Status: model.Status{Pipelines: []string{"auto@v1", "review@v1"}}}
	gone := &model.Runner{ID: bson.NewObjectID(), Name: "old", Status: model.Status{Pipelines: []string{"secret@v9"}}}
	now := time.Now()
	gone.RevokedAt = &now
	d := PageData{
		ProjectKeys: []string{"HERO"}, DefaultsProject: "HERO", Runners: []*model.Runner{rn, gone},
		Defaults: []*model.RunDefault{{ProjectKey: "HERO", Mode: model.ModeAuto, Pipeline: "legacy@v2"}},
	}
	var buf bytes.Buffer
	require.NoError(t, defaultsPanel(d).Render(context.Background(), &buf))
	html := buf.String()
	require.Contains(t, html, `<option value="">built in (auto@v1)</option>`)
	require.Contains(t, html, `<option value="review@v1">review@v1</option>`)
	require.Contains(t, html, `<option value="legacy@v2" selected>legacy@v2</option>`, "a saved pipeline stays selectable")
	require.NotContains(t, html, "secret@v9", "a revoked machine's pipelines are not offered")
	require.Contains(t, html, "pipeline legacy@v2", "the row names it")
	require.Contains(t, html, `id="help-defaults"`)

	d.Defaults = nil
	buf.Reset()
	require.NoError(t, defaultsPanel(d).Render(context.Background(), &buf))
	require.NotContains(t, buf.String(), "· pipeline ", "no row, no pipeline part")
}
