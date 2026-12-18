package views

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

func twoLogins() []Machine {
	return []Machine{{ID: "m1", Label: "mac", Name: "mac", Profiles: []model.Profile{
		{Name: "personal", Exists: true, Default: true, Login: model.LoginIn, Email: "a***@example.com", Plan: "pro"},
		{Name: "work", Exists: true, Login: model.LoginIn, Email: "b***@corp.example", Plan: "team"},
		{Name: "gone", Exists: false},
	}}}
}

func TestLoginChoices(t *testing.T) {
	got := LoginChoices(twoLogins())
	require.Equal(t, []LoginChoice{
		{Value: "m1:personal", Machine: "m1", Label: "personal · a***@example.com · pro", Short: "personal · a***@example.com · pro"},
		{Value: "m1:work", Machine: "m1", Label: "work · b***@corp.example · team", Short: "work · b***@corp.example · team"},
	}, got, "a gone folder is not offered; one machine: no machine prefix")

	assert.Nil(t, LoginChoices([]Machine{{Name: "mac", Profiles: []model.Profile{{Name: "default", Exists: true}}}}), "one login: nothing to pick")

	two := append(twoLogins(), Machine{ID: "m2", Name: "studio", Profiles: []model.Profile{{Name: "ci", Exists: true}}})
	assert.Equal(t, "studio · ci", LoginChoices(two)[2].Label, "several machines: the machine comes first")
	assert.Equal(t, "ci", LoginChoices(two)[2].Short, "without the machine once one is chosen")
}

func TestLoginLine(t *testing.T) {
	id, err := bson.ObjectIDFromHex("6b249ccf630c7f3d4caa7dca")
	require.NoError(t, err)
	ms := []Machine{{ID: id.Hex(), Profiles: twoLogins()[0].Profiles}}
	run := &model.Run{Mode: model.ModeHandsOn, RunnerID: &id}

	assert.Equal(t, "login personal · a***@example.com · pro", loginLine(run, ms), "no pick: the machine's default")
	run.Profile = "work"
	assert.Equal(t, "login work · b***@corp.example · team", loginLine(run, ms))
	run.Profile = "retired"
	assert.Equal(t, "login retired", loginLine(run, ms), "a profile the machine no longer lists: the name only")
	run.Profile, run.RunnerID, run.PinnedRunnerID = "", nil, &id
	assert.Contains(t, loginLine(run, ms), "login personal", "a queued run is on its pinned machine")
	assert.Empty(t, loginLine(&model.Run{Mode: model.ModeAuto, RunnerID: &id}, ms), "an agent run has no login line")
}

// Profile names and accounts are written by the machine: the picker and the
// run line escape them.
func TestRunsFragment_LoginPickerAndLineAreEscaped(t *testing.T) {
	id := bson.NewObjectID()
	evil := `<img src=x onerror=alert(1)>`
	d := RunsData{
		TaskID: "t", ForAgent: true,
		Machines: []Machine{
			{ID: id.Hex(), Label: "mac", Name: "mac", Profiles: []model.Profile{{Name: "a", Exists: true, Default: true}, {Name: evil, Exists: true, Org: evil}}},
		},
		Runs: []*model.Run{{ID: bson.NewObjectID(), Mode: model.ModeHandsOn, State: model.RunCleaned, RunnerID: &id, Profile: evil}},
	}
	var buf bytes.Buffer
	require.NoError(t, RunsFragment(d).Render(context.Background(), &buf))
	out := buf.String()
	assert.Contains(t, out, `id="task-runs-profile"`)
	assert.Contains(t, out, `data-testid="run-login-used"`)
	assert.NotContains(t, out, "<img src=x", "no live markup from a profile name")
	assert.True(t, strings.Contains(out, "&lt;img"), "the name is shown as text")
	assert.Contains(t, out, `value="`+id.Hex()+`:a"`, "the pick carries its machine")
}
