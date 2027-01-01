package views

import (
	"bytes"
	"context"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

// A redraw of the card keeps what the person picked, and "ask first" always
// goes out as an explicit off, so a start never does more than the page shows.
func TestDangerPicker_ShowsWhatTheStartWillDo(t *testing.T) {
	picked := regexp.MustCompile(`<option value="(on|off|)" selected>`)
	for name, tc := range map[string]struct {
		byDefault bool
		pick      string
		value     string
		danger    bool
	}{
		"guarded project":                       {false, "", "off", false},
		"guarded project, danger picked":        {false, "on", "on", true},
		"danger project":                        {true, "", "", true},
		"danger project, ask first picked":      {true, "off", "off", false},
		"default turned on under an open page":  {true, "off", "off", false},
		"default turned off under an open page": {false, "", "off", false},
	} {
		t.Run(name, func(t *testing.T) {
			var b bytes.Buffer
			require.NoError(t, RunsFragment(RunsData{TaskID: "t1", ForAgent: true, Pipeline: model.SessionPipeline, DefaultDanger: tc.byDefault, PickedDanger: tc.pick}).Render(context.Background(), &b))
			got := picked.FindAllStringSubmatch(b.String(), -1)
			require.Len(t, got, 1)
			require.Equal(t, tc.value, got[0][1])
			require.Contains(t, b.String(), `hx-include="#task-runs-danger"`, "a refresh carries the choice")
			if tc.danger {
				require.Contains(t, b.String(), "DANGER MODE")
			} else {
				require.NotContains(t, b.String(), "DANGER MODE")
			}
		})
	}
}

// A standard run has every call allowed by its sandbox: the card says so and
// offers no choice that would do nothing. In a danger project the picker stays
// for Open Claude, which is refused there.
func TestDangerPicker_StandardRun(t *testing.T) {
	render := func(d RunsData) string {
		var b bytes.Buffer
		d.TaskID, d.ForAgent = "t1", true
		require.NoError(t, RunsFragment(d).Render(context.Background(), &b))
		return b.String()
	}
	const chip, picker = `data-testid="run-sandbox-allowed"`, `data-testid="run-danger-pick"`
	for _, p := range []string{"", model.DefaultPipeline, "review@v1"} {
		got := render(RunsData{Pipeline: p, PickedDanger: model.DangerOn})
		require.Contains(t, got, chip)
		require.NotContains(t, got, picker)
		require.NotContains(t, got, "DANGER MODE")
		got = render(RunsData{Pipeline: p, DefaultDanger: true})
		require.Contains(t, got, "Open Claude: refused")
		require.NotContains(t, got, "approvals: ask first")
		require.NotContains(t, got, "DANGER MODE")
	}
	for _, p := range []string{model.SessionPipeline, model.CodexPipeline} {
		got := render(RunsData{Pipeline: p})
		require.NotContains(t, got, chip)
		require.Contains(t, got, picker)
	}
}
