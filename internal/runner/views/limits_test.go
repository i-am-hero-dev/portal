package views

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/claudelimits"
	"iamhero.dev/internal/runner/model"
)

var limitsNow = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC) // a Friday

func pct(v float64) *float64 { return &v }

func renderWith(t *testing.T, ps ...model.Profile) string {
	t.Helper()
	r := &model.Runner{ID: bson.NewObjectID(), Name: "mac", LastSeenAt: &limitsNow, Status: model.Status{Version: "v1", Profiles: ps}}
	var buf bytes.Buffer
	require.NoError(t, RunnersPanel(PageData{Now: limitsNow, Runners: []*model.Runner{r}}).Render(context.Background(), &buf))
	return buf.String()
}

// A profile at 40% weekly and 70% 5-hour shows both bars with their reset times.
func TestProfileLimits_ShowsBothWindowsWithReset(t *testing.T) {
	sat := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC)
	html := renderWith(t, model.Profile{Name: "work", Exists: true, Limits: &claudelimits.Limits{
		Weekly:   claudelimits.Window{Used: pct(40), ResetsAt: &sat, At: limitsNow.Add(-5 * time.Minute)},
		FiveHour: claudelimits.Window{Used: pct(70), ResetsAt: &today, At: limitsNow.Add(-5 * time.Minute)},
		Source:   claudelimits.SourceCache,
	}})
	assert.Contains(t, html, ">40%</b>")
	assert.Contains(t, html, ">70%</b>")
	assert.Contains(t, html, "resets Sat 09:00 UTC")
	assert.Contains(t, html, "resets Fri 15:00 UTC")
	assert.Contains(t, html, `width:40%;background:var(--t-orange);"`)
	assert.NotContains(t, html, "data-stale")
	assert.NotContains(t, html, "unknown ·")
}

// A failed source is shown as unknown with its reason, never as 0%.
func TestProfileLimits_FailedSourceIsUnknownNotZero(t *testing.T) {
	html := renderWith(t, model.Profile{Name: "old", Exists: true, Limits: &claudelimits.Limits{Reason: claudelimits.ReasonNotSignedIn}})
	assert.Equal(t, 2, strings.Count(html, "unknown · not signed in"))
	assert.NotContains(t, html, "%</b>")
	assert.NotContains(t, html, `role="meter"`)
}

// An absent 5-hour window is unknown beside a known weekly one.
func TestProfileLimits_AbsentWindowIsNotReported(t *testing.T) {
	html := renderWith(t, model.Profile{Name: "p", Exists: true, Limits: &claudelimits.Limits{
		Weekly: claudelimits.Window{Used: pct(47), At: limitsNow},
	}})
	assert.Contains(t, html, ">47%</b>")
	assert.Contains(t, html, "unknown · not reported")
}

// A reading 3 hours old is marked stale with its age.
func TestProfileLimits_StaleShowsAge(t *testing.T) {
	html := renderWith(t, model.Profile{Name: "p", Exists: true, Limits: &claudelimits.Limits{
		Weekly: claudelimits.Window{Used: pct(40), At: limitsNow.Add(-3 * time.Hour)},
	}})
	assert.Contains(t, html, "stale · 3h ago")
	assert.Contains(t, html, `data-stale`)
	assert.Contains(t, html, `aria-valuetext="40% used, reading 3h ago"`)
	assert.Contains(t, html, "background:var(--t-dim);")
}

// A runner that reports no limits shows no limits block; a hostile profile
// name stays text.
func TestProfileLimits_OlderRunnerAndHostileName(t *testing.T) {
	html := renderWith(t, model.Profile{Name: "default", Exists: true},
		model.Profile{Name: "<img src=x onerror=alert(1)>", Exists: true, Limits: &claudelimits.Limits{Weekly: claudelimits.Window{Used: pct(10), At: limitsNow}}})
	assert.Equal(t, 1, strings.Count(html, `data-testid="profile-limits"`))
	assert.NotContains(t, html, "<img src=x")
	assert.Contains(t, html, "&lt;img src=x")
}

func TestResetWords(t *testing.T) {
	assert.Equal(t, "Sat 09:00 UTC", resetWords(time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC), limitsNow))
	assert.Equal(t, "Mon 2026-12-28 09:00 UTC", resetWords(time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC), limitsNow))
	assert.Equal(t, "2026-12-18 08:00 UTC", resetWords(time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC), limitsNow))
}

// The warning is shown under the profile's bars as an estimate, escaped, and
// only for the profile it belongs to.
func TestProfileLimits_WarningIsAnEstimateAndEscaped(t *testing.T) {
	r := &model.Runner{ID: bson.NewObjectID(), Name: "mac", LastSeenAt: &limitsNow, Status: model.Status{Version: "v1", Profiles: []model.Profile{
		{Name: "<img src=x onerror=alert(1)>", Exists: true, Limits: &claudelimits.Limits{Weekly: claudelimits.Window{Used: pct(60), At: limitsNow}}},
		{Name: "calm", Exists: true, Limits: &claudelimits.Limits{Weekly: claudelimits.Window{Used: pct(5), At: limitsNow}}},
	}}}
	warn := map[string]string{WarningKey(r.ID.Hex(), "<img src=x onerror=alert(1)>"): "<img src=x onerror=alert(1)> may run out Sat ~09:00 UTC (estimate), resets Mon 09:00 UTC"}
	var buf bytes.Buffer
	require.NoError(t, RunnersPanel(PageData{Now: limitsNow, Runners: []*model.Runner{r}, LimitWarnings: warn}).Render(context.Background(), &buf))
	html := buf.String()
	assert.Equal(t, 1, strings.Count(html, `data-testid="limit-warning"`))
	assert.Contains(t, html, "(estimate)")
	assert.Contains(t, html, "ESTIMATE")
	assert.NotContains(t, html, "<img src=x")
}
