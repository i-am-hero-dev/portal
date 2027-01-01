package views

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	projectmodel "iamhero.dev/internal/project/model"
)

func TestSettings_GoneAndManagerSessions(t *testing.T) {
	now := time.Date(2026, 12, 31, 18, 0, 0, 0, time.UTC)
	st := &orchestrator.State{At: now, Settings: &model.Settings{Sessions: []string{"gone", "old", "pm"}, Reviewers: []string{"alive"}}}
	v := NewSettingsView(&projectmodel.Project{}, st, []orchestrator.Session{
		{ID: "alive"},
		{ID: "gone", GoneSince: now.Add(-6 * time.Hour)},
		{ID: "old", GoneSince: now.Add(-orchestrator.GoneShown)},
		{ID: "never-chosen", GoneSince: now.Add(-48 * time.Hour)},
		{ID: "pm", NoWork: true, NoReview: true, KeyRole: "Project manager"},
		{ID: "old-pm", NoWork: true, NoReview: true, Name: "old manager", GoneSince: now.Add(-orchestrator.GoneShown)},
		{ID: "yesterday", GoneSince: now.Add(-20 * time.Hour)},
	})
	var html strings.Builder
	require.NoError(t, SettingsForm(v).Render(t.Context(), &html))
	page := html.String()

	assert.Contains(t, page, "gone since 12:00 UTC")
	assert.Contains(t, page, `value="tasks:gone" selected`)
	assert.Contains(t, page, `type="hidden" name="use" value="tasks:old"`, "Save keeps the choice")
	assert.NotContains(t, page, "never-chosen")
	assert.Contains(t, page, "· project manager")
	assert.NotContains(t, page, "old manager", "a manager leaves the list after a day too")
	assert.Contains(t, page, "gone since 30 Dec 22:00 UTC")
	assert.NotContains(t, page, ":pm\"", "no control, and nothing to store")
}
