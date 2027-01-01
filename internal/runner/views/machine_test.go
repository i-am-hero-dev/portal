package views

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

func TestMachineLine(t *testing.T) {
	assert.Equal(t, "on Studio as alice · Mac Studio (Apple M2 Ultra) · macOS 15.2",
		machineLine(model.Machine{Computer: "Studio", User: "alice", Model: "Mac Studio (Apple M2 Ultra)", OS: "macOS 15.2"}))
	assert.Equal(t, "on box · Ubuntu 24.04", machineLine(model.Machine{Computer: "box", OS: "Ubuntu 24.04"}))
	assert.Equal(t, "as bob", machineLine(model.Machine{User: "bob"}))
	assert.Empty(t, machineLine(model.Machine{}), "an older runner: no line")
}

// Two runners with the same name on different computers show their own
// computer and user; the identity is text, never markup; an old runner shows
// no machine line.
func TestRunnersPanel_TellsSameNamedMachinesApart_Escaped(t *testing.T) {
	now := time.Now()
	mk := func(m model.Machine) *model.Runner {
		return &model.Runner{ID: bson.NewObjectID(), Name: "mac", Host: "mac.local", LastSeenAt: &now, Status: model.Status{Version: "v1", Machine: m}}
	}
	d := PageData{Now: now, Runners: []*model.Runner{
		mk(model.Machine{Computer: "Studio", User: "alice"}),
		mk(model.Machine{Computer: "Laptop", User: "bob"}),
		mk(model.Machine{Computer: "<img src=x onerror=alert(1)>", User: "<script>x</script>"}),
		mk(model.Machine{}),
	}}
	var buf bytes.Buffer
	require.NoError(t, RunnersPanel(d).Render(context.Background(), &buf))
	html := buf.String()
	assert.Contains(t, html, "on Studio as alice")
	assert.Contains(t, html, "on Laptop as bob")
	assert.NotContains(t, html, "<img src=x")
	assert.NotContains(t, html, "<script>x")
	assert.Contains(t, html, "&lt;img src=x")
	assert.Equal(t, 3, bytes.Count(buf.Bytes(), []byte(`data-testid="runner-machine"`)), "the old runner has no line")
	assert.Contains(t, html, `id="help-runners"`)
}

// Profiles show by name; a folder that is gone is marked; a hostile name is
// text, not markup; a runner that reported none has no profiles line.
func TestRunnersPanel_ProfilesAreEscapedAndMarked(t *testing.T) {
	now := time.Now()
	r := &model.Runner{ID: bson.NewObjectID(), Name: "mac", LastSeenAt: &now, Status: model.Status{Version: "v1", Profiles: []model.Profile{
		{Name: "default", Exists: true}, {Name: "work", Exists: false}, {Name: "<img src=x onerror=alert(1)>", Exists: true},
	}}}
	old := &model.Runner{ID: bson.NewObjectID(), Name: "old", LastSeenAt: &now, Status: model.Status{Version: "v1"}}
	var buf bytes.Buffer
	require.NoError(t, RunnersPanel(PageData{Now: now, Runners: []*model.Runner{r, old}}).Render(context.Background(), &buf))
	html := buf.String()
	assert.Contains(t, html, ">default<")
	assert.Contains(t, html, "work · folder gone")
	assert.NotContains(t, html, "<img src=x")
	assert.Contains(t, html, "&lt;img src=x")
	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`data-testid="runner-profiles"`)))
}

// S4: a hostile organisation name (or e-mail, or plan) is text, never markup;
// the line says "not signed in" for a logged-out profile and nothing for an
// unknown one.
func TestRunnersPanel_AccountLineIsEscaped(t *testing.T) {
	now := time.Now()
	r := &model.Runner{ID: bson.NewObjectID(), Name: "mac", LastSeenAt: &now, Status: model.Status{Version: "v1", Profiles: []model.Profile{
		{Name: "a", Exists: true, Login: model.LoginIn, Email: "a***@example.com", Plan: "max_20x", Org: "<img src=x onerror=alert(1)>"},
		{Name: "b", Exists: true, Login: model.LoginOut},
		{Name: "c", Exists: true},
	}}}
	var buf bytes.Buffer
	require.NoError(t, RunnersPanel(PageData{Now: now, Runners: []*model.Runner{r}}).Render(context.Background(), &buf))
	html := buf.String()
	assert.NotContains(t, html, "<img src=x")
	assert.Contains(t, html, "a***@example.com · max_20x · &lt;img src=x onerror=alert(1)&gt;")
	assert.Contains(t, html, "not signed in")
	assert.Equal(t, "", accountLine(model.Profile{Name: "c", Exists: true}))
	assert.Equal(t, "signed in", accountLine(model.Profile{Login: model.LoginIn}))
}

// A Make default button sits next to every login that is not the default and
// whose folder is there; a pending request is said on the runner.
func TestRunnersPanel_MakeDefaultButton(t *testing.T) {
	now := time.Now()
	id := bson.NewObjectID()
	r := &model.Runner{ID: id, Name: "mac", SetDefault: "work", SetDefaultAt: now.Add(-3 * time.Minute), Status: model.Status{Version: "v1", Profiles: []model.Profile{
		{Name: "personal", Exists: true, Default: true}, {Name: "work", Exists: true}, {Name: "gone", Exists: false},
	}}}
	var buf bytes.Buffer
	require.NoError(t, RunnersPanel(PageData{Now: now, Runners: []*model.Runner{r}}).Render(context.Background(), &buf))
	html := buf.String()
	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte(`/default-login"`)), "work only: not the default, not the gone one")
	assert.Contains(t, html, `/settings/runners/`+id.Hex()+`/default-login`)
	assert.Contains(t, html, `aria-label="Make work the default login of mac"`)
	assert.Contains(t, html, `data-testid="runner-default-pending"`)
	assert.Contains(t, html, "default login change to work requested", "the age is said")
	assert.Contains(t, html, "the runner is offline, it applies when it connects", "an offline runner says so")
	assert.Contains(t, html, "personal · default")
}

// The runner's answer to a default-login request is shown in its row: changed,
// or refused with its reason (machine text, escaped); a request without an
// answer stays "waiting".
func TestRunnersPanel_DefaultResultLine(t *testing.T) {
	now := time.Now()
	render := func(r *model.Runner) string {
		var buf bytes.Buffer
		require.NoError(t, RunnersPanel(PageData{Now: now, Runners: []*model.Runner{r}}).Render(context.Background(), &buf))
		return buf.String()
	}
	base := func() *model.Runner {
		return &model.Runner{ID: bson.NewObjectID(), Name: "mac", LastSeenAt: &now, Status: model.Status{Version: "v1", Profiles: []model.Profile{{Name: "work", Exists: true}}}}
	}
	r := base()
	r.DefaultResult = &model.DefaultChange{Profile: "work", Reason: "<img src=x onerror=alert(1)>", At: now.Add(-2 * time.Minute)}
	html := render(r)
	assert.Contains(t, html, "default login not changed to work: the runner refused it (&lt;img src=x onerror=alert(1)&gt;), 2m ago")
	assert.NotContains(t, html, "<img src=x")

	r = base()
	r.DefaultResult = &model.DefaultChange{Profile: "work", Applied: true, At: now.Add(-2 * time.Minute)}
	assert.Contains(t, render(r), "default login changed to work, 2m ago")

	r = base()
	r.SetDefault, r.SetDefaultAt = "work", now.Add(-3*time.Hour)
	r.DefaultResult = &model.DefaultChange{Profile: "work", Applied: true}
	html = render(r)
	assert.Contains(t, html, "waiting for the runner&#39;s answer")
	assert.Contains(t, html, "3h ago", "an unanswered request keeps its age")
	assert.NotContains(t, html, "default login changed to work", "the old answer is hidden while a new request waits")
}
