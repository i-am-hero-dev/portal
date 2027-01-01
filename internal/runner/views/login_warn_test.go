package views

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/claudelimits"
	"iamhero.dev/internal/runner/model"
)

var warnNow = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

func win(used float64, age time.Duration, resets *time.Time) claudelimits.Window {
	return claudelimits.Window{Used: &used, At: warnNow.Add(-age), ResetsAt: resets}
}

func prof(name string, def bool, weekly, five claudelimits.Window) model.Profile {
	return model.Profile{Name: name, Exists: true, Default: def, Login: model.LoginIn, Limits: &claudelimits.Limits{Weekly: weekly, FiveHour: five}}
}

// S1: personal at 99% weekly warns with its reset and offers work (20%).
func TestLoginWarnings_NearLimitPointsToALoginWithRoom(t *testing.T) {
	reset := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	ms := []Machine{{ID: "m1", Name: "mac", Profiles: []model.Profile{
		prof("personal", true, win(99, time.Minute, &reset), win(10, time.Minute, nil)),
		prof("work", false, win(20, time.Minute, nil), win(5, time.Minute, nil)),
	}}}
	ws := LoginWarnings(ms, warnNow)
	require.Len(t, ws, 2, "the login's own key and the default key")
	assert.Equal(t, "m1:personal", ws[0].Key)
	assert.Equal(t, "", ws[1].Key)
	assert.Equal(t, WarnNear, ws[0].Kind)
	assert.Equal(t, "personal at 99% weekly, resets Sat 09:00 UTC", ws[0].Text)
	require.Len(t, ws[0].Alts, 1)
	assert.Equal(t, LoginAlt{Value: "m1:work", Text: "use work (20% weekly, 5% 5-hour)"}, ws[0].Alts[0])
}

func TestLoginWarnings_ThresholdsAreFiveHour95AndWeekly98(t *testing.T) {
	ms := func(w, f float64) []Machine {
		return []Machine{{ID: "m", Profiles: []model.Profile{prof("a", false, win(w, 0, nil), win(f, 0, nil))}}}
	}
	assert.Empty(t, LoginWarnings(ms(97.9, 94.9), warnNow), "just under both: no warning")
	assert.Len(t, LoginWarnings(ms(98, 0), warnNow), 1)
	assert.Len(t, LoginWarnings(ms(0, 95), warnNow), 1)
}

// S2: a reading 3 hours old is unknown with its age, not under the limit.
func TestLoginWarnings_StaleOrMissingIsUnknownNeverSafe(t *testing.T) {
	ms := []Machine{{ID: "m1", Profiles: []model.Profile{
		prof("personal", true, win(10, 3*time.Hour, nil), win(10, 3*time.Hour, nil)),
		{Name: "old", Exists: true},
		{Name: "out", Exists: true, Limits: &claudelimits.Limits{Reason: claudelimits.ReasonNotSignedIn}},
	}}}
	ws := LoginWarnings(ms, warnNow)
	byKey := map[string]LoginWarning{}
	for _, w := range ws {
		byKey[w.Key] = w
		assert.Equal(t, WarnUnknown, w.Kind)
	}
	assert.Equal(t, "personal: use unknown (weekly reading 3h ago; 5-hour reading 3h ago)", byKey["m1:personal"].Text)
	assert.Contains(t, byKey["m1:old"].Text, "this runner does not report it")
	assert.Contains(t, byKey["m1:out"].Text, "not signed in")
	for _, w := range ws {
		assert.Empty(t, w.Alts, "no login has a fresh reading, so none has room")
	}
}

func TestLoginWarnings_AnUnknownWindowIsNotRoom(t *testing.T) {
	ms := []Machine{{ID: "m1", Profiles: []model.Profile{
		prof("hot", false, win(99, 0, nil), win(1, 0, nil)),
		{Name: "half", Exists: true, Limits: &claudelimits.Limits{Weekly: win(1, 0, nil)}},
	}}}
	ws := LoginWarnings(ms, warnNow)
	require.NotEmpty(t, ws)
	assert.Empty(t, ws[0].Alts)
}

// S3: the warning is information. The picker and the buttons stay, the
// warning offers a pick and carries no block; the select value is unchanged.
func TestRunsFragment_WarningDoesNotBlockTheStart(t *testing.T) {
	ms := []Machine{{ID: "m1", Label: "mac", Name: "mac", Profiles: []model.Profile{
		prof("personal", true, win(99, 0, nil), win(1, 0, nil)),
		prof("work", false, win(20, 0, nil), win(5, 0, nil)),
	}}}
	var buf bytes.Buffer
	require.NoError(t, RunsFragment(RunsData{TaskID: "t", ForAgent: true, Machines: ms, Now: warnNow}).Render(context.Background(), &buf))
	out := buf.String()
	assert.Contains(t, out, `data-testid="run-login-warn"`)
	assert.Contains(t, out, `data-login-pick="m1:work"`, "one click on the picker")
	assert.Contains(t, out, `id="task-runs-hands-on"`, "Open Claude is still there")
	assert.NotContains(t, out, `id="task-runs-hands-on" disabled`)
	assert.Contains(t, out, `<option value="">`, "the default is still selected")
}

func TestRunsFragment_WarningTextIsEscaped(t *testing.T) {
	ms := []Machine{{ID: "m1", Name: "mac", Profiles: []model.Profile{
		prof(`<img src=x onerror=alert(1)>`, true, win(99, 0, nil), win(1, 0, nil)),
		prof("work", false, win(1, 0, nil), win(1, 0, nil)),
	}}}
	var buf bytes.Buffer
	require.NoError(t, RunsFragment(RunsData{TaskID: "t", ForAgent: true, Machines: ms, Now: warnNow}).Render(context.Background(), &buf))
	assert.NotContains(t, buf.String(), "<img src=x")
}

// With "any machine" the start may land on any machine: each machine whose
// default login is near its limit or unknown gets its own default warning,
// named by machine, even when another machine's default is fine. Picking a
// machine shows only that one's (hiddenAt; the page script does the same).
func TestLoginWarnings_AnyMachineWarnsForEveryDefaultThatNeedsIt(t *testing.T) {
	ms := []Machine{
		{ID: "m1", Name: "mac", Profiles: []model.Profile{prof("personal", true, win(30, time.Minute, nil), win(10, time.Minute, nil))}},
		{ID: "m2", Name: "studio", Profiles: []model.Profile{prof("work", true, win(99, time.Minute, nil), win(10, time.Minute, nil))}},
		{ID: "m3", Name: "lab", Profiles: []model.Profile{prof("main", true, win(10, 3*time.Hour, nil), win(10, 3*time.Hour, nil))}},
	}
	var defaults []LoginWarning
	for _, w := range LoginWarnings(ms, warnNow) {
		if w.Key == "" {
			defaults = append(defaults, w)
		}
	}
	require.Len(t, defaults, 2, "mac's default is fine, so it has none")
	assert.Equal(t, "m2", defaults[0].Machine)
	assert.Equal(t, WarnNear, defaults[0].Kind)
	assert.Equal(t, "on studio, work at 99% weekly", defaults[0].Text)
	assert.Equal(t, "m3", defaults[1].Machine)
	assert.Equal(t, WarnUnknown, defaults[1].Kind)
	assert.Contains(t, defaults[1].Text, "on lab, main: use unknown")

	assert.False(t, defaults[0].hiddenAt(""), "any machine: all show")
	assert.False(t, defaults[0].hiddenAt("m2"))
	assert.True(t, defaults[0].hiddenAt("m1"), "another machine is chosen")

	one := LoginWarnings(ms[1:2], warnNow)
	assert.Equal(t, "work at 99% weekly", one[len(one)-1].Text, "one machine: no machine name")
}

// While a machine is chosen the login picker offers only that machine's logins
// (disabled and hidden options on the first render; the page script does the
// same on a change), and one polite live region repeats the visible warning
// for screen readers: empty on load, so nothing is announced unasked. The
// warnings themselves are not live regions, or each would announce itself.
func TestRunsFragment_LoginPickerFollowsTheChosenMachineAndHasALiveRegion(t *testing.T) {
	ms := []Machine{
		{ID: "m1", Label: "mac", Name: "mac", Profiles: []model.Profile{prof("personal", true, win(1, 0, nil), win(1, 0, nil)), prof("work", false, win(1, 0, nil), win(1, 0, nil))}},
		{ID: "m2", Label: "studio", Name: "studio", Profiles: []model.Profile{prof("main", true, win(99, 0, nil), win(1, 0, nil))}},
	}
	render := func(chosen string) string {
		var buf bytes.Buffer
		require.NoError(t, RunsFragment(RunsData{TaskID: "t", ForAgent: true, Machines: ms, DefaultRunner: chosen, Now: warnNow}).Render(context.Background(), &buf))
		return buf.String()
	}
	out := render("m1")
	assert.Contains(t, out, `<option value="m2:main" data-login-machine="m2" data-login-short="main · signed in" disabled hidden>`, "another machine's login is off")
	assert.Contains(t, out, `<option value="m1:work" data-login-machine="m1" data-login-short="work · signed in">`, "the chosen machine's login is on")
	assert.Contains(t, out, `id="task-runs-login-live" class="sr-only" role="status" aria-live="polite"`)
	assert.Contains(t, out, `data-testid="run-login-live"></span>`, "empty on load")
	assert.NotContains(t, out, `role="status" data-login-warn`, "the warning itself is not a live region")

	any := render("")
	assert.NotContains(t, any, "disabled hidden", "any machine: every login is offered")
}
