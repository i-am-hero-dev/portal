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
	require.Regexp(t, `<label for="df-automerge"[^>]*>merge</label>`, html)
	require.NotRegexp(t, `name="automerge"[^>]*checked`, html, "never ticked for a project without defaults")
	require.Contains(t, html, "squash-merges a PR that iamhero or an agent run opened for a task of this project once all its checks pass and a review by another model says ok to its last commit")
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
		ProjectRepos: map[string][]string{"HERO": {"alice/portal"}},
		Defaults:     []*model.RunDefault{{ProjectKey: "HERO", Mode: model.ModeAuto, RunnerID: &rn.ID, DefaultRepo: "alice/portal", AutoMerge: true, RequiredChecks: []string{"test", "lint"}}},
	}
	var buf bytes.Buffer
	require.NoError(t, defaultsPanel(d).Render(context.Background(), &buf))
	html := buf.String()
	require.Contains(t, html, `<option value="HERO" selected>`)
	require.Contains(t, html, `<option value="auto" selected>`)
	require.Contains(t, html, `<option value="`+rn.ID.Hex()+`" selected>studio`)
	require.NotContains(t, html, `<option value="`+other.ID.Hex()+`" selected>`)
	require.Contains(t, html, `<option value="alice/portal" selected>`)
	require.Regexp(t, `name="automerge" checked`, html)
	require.Contains(t, html, `value="test, lint"`)
	require.Contains(t, html, `hx-get="/settings/runners/panel" hx-trigger="change" hx-target="#run-defaults" hx-select="#run-defaults"`, "picking another project refills the form")

	// After a refused save the form has the choices as sent; the row keeps the saved ones.
	sent := d
	sent.DefaultsPicked = &model.RunDefault{Mode: model.ModeHandsOn, RunnerID: &other.ID, Pipeline: "review@v1"}
	buf.Reset()
	require.NoError(t, defaultsPanel(sent).Render(context.Background(), &buf))
	require.Contains(t, buf.String(), `<option value="hands-on" selected>`)
	require.Contains(t, buf.String(), `<option value="`+other.ID.Hex()+`" selected>laptop`)
	require.NotContains(t, buf.String(), `<option value="alice/portal" selected>`)
	require.Contains(t, buf.String(), `<option value="review@v1" selected>`)
	require.Contains(t, buf.String(), "machine studio")
	require.Equal(t, model.ModeAuto, d.Defaults[0].Mode)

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
	require.Contains(t, html, `data-dialog-open="help-defaults"`)

	d.Defaults = nil
	buf.Reset()
	require.NoError(t, defaultsPanel(d).Render(context.Background(), &buf))
	require.NotContains(t, buf.String(), "· pipeline ", "no row, no pipeline part")
}

// Only who connected GitHub to a shared tenant is asked about it, repo by repo,
// and a sign-in that may not tick a repo keeps the ticks by saving.
func TestRunDefaults_GitHubChoiceOnlyWithAConnection(t *testing.T) {
	d := PageData{
		ProjectKeys: []string{"DEMO"}, SharedTenant: true, Defaults: []*model.RunDefault{{ProjectKey: "DEMO", LendRepos: []string{"acme/app"}}},
		ProjectRepos: map[string][]string{"DEMO": {"acme/app", "acme/payroll", "other/lib"}},
	}
	render := func() string {
		var b bytes.Buffer
		require.NoError(t, defaultsPanel(d).Render(context.Background(), &b))
		return b.String()
	}
	out := render()
	require.NotContains(t, out, `name="lend_repo"`)
	require.Contains(t, out, "must also have ticked the repo")
	d.GitHubAccounts = []string{"Acme"}
	out = render()
	require.Contains(t, out, `name="lend_repo" value="acme/app" checked`)
	require.Regexp(t, `name="lend_repo" value="acme/payroll" class`, out, "a repo added later starts unticked")
	require.NotContains(t, out, `value="other/lib" class="h-4`, "not under this connection")
	require.Contains(t, out, "my GitHub: other members may use it, and read its new issues and PRs, in acme/app")
	require.NotContains(t, out, "you added it:")
	d.AddedRepos = map[string][]string{"DEMO": {"acme/payroll"}}
	require.Regexp(t, `(?s)value="acme/payroll".*you added it:`, render())
	d.LendLocked = true
	out = render()
	require.Regexp(t, `value="acme/app" checked class`, out, "a limited sign-in can untick")
	require.Regexp(t, `value="acme/payroll" disabled`, out, "but not tick")
	d.LendLocked, d.DefaultsErr, d.LendPicked = false, "refused", []string{"acme/payroll"}
	require.Contains(t, render(), `name="lend_repo" value="acme/payroll" checked`, "a failed save keeps what was ticked")
	d.GitHubAccounts = []string{"nobody"}
	require.Contains(t, render(), "When another member adds one, they do not until you tick it here.")
}

// What only iamhero starts is not offered, although an updated runner announces it.
func TestPipelineChoices_WithoutOnlyByHub(t *testing.T) {
	rn := &model.Runner{Status: model.Status{Pipelines: []string{"auto@v1", model.RepairPipeline, model.QAPipeline, "check@v1"}}}
	require.Equal(t, []string{"auto@v1", "check@v1"}, pipelineChoices(&PageData{Runners: []*model.Runner{rn}}, model.RepairPipeline))
}
