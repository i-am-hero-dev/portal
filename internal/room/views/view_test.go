package views_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/room/model"
	"iamhero.dev/internal/room/views"
)

// payloads are agent-written texts that must stay inert text.
var payloads = []string{
	`<img src=x onerror=alert(1)>`,
	`<script>alert(1)</script>`,
	`[x](javascript:alert(1))`,
}

func render(t *testing.T, d views.PanelData) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, views.Panel(d).Render(context.Background(), &buf))
	return buf.String()
}

func TestPanel_AgentTextIsEscaped(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 5, 0, 0, time.UTC)
	for _, p := range payloads {
		lines := []model.Line{
			{ID: bson.NewObjectID(), Kind: model.KindSay, Author: p, Machine: p, Text: p, CreatedAt: at},
		}
		members := []model.Member{{Session: "abcdef123456", Name: p, Machine: p, Why: []model.Why{model.WhyJoined}}}
		out := render(t, views.NewPanelData("HERO-1", "/tasks/x/room", lines, members))
		assert.NotContains(t, out, "<img src=x", p)
		assert.NotContains(t, out, "<script>alert", p)
		assert.NotContains(t, out, `href="javascript:`, p)
		assert.NotContains(t, out, "<a ", "the panel draws no links from line text: "+p)
	}
}

func TestPanel_LineShape(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 5, 7, 0, time.UTC)
	lines := []model.Line{
		{ID: bson.NewObjectID(), Kind: model.KindSay, Author: "alpha", Machine: "mac1", Text: "hello", CreatedAt: at},
		{ID: bson.NewObjectID(), Kind: model.KindRequest, FromOwner: true, Author: "owner", Text: "do it", CreatedAt: at.Add(time.Minute)},
		{ID: bson.NewObjectID(), Kind: model.KindSystem, Author: "iamhero", Text: "claimed", CreatedAt: at.Add(2 * time.Minute)},
	}
	out := render(t, views.NewPanelData("HERO-1", "/tasks/x/room", lines, nil))
	assert.Contains(t, out, `>09:05<`)
	assert.Contains(t, out, `title="2026-12-17 09:05:07 UTC"`)
	assert.Contains(t, out, "alpha · mac1")
	assert.Contains(t, out, ">you<")

	lines[1].TenantID, lines[1].OwnerID = "team", "alice"
	lines[1].HideFrom("bob")
	out = render(t, views.NewPanelData("HERO-1", "/tasks/x/room", lines, nil))
	assert.NotContains(t, out, ">you</span>", "another member's line")
	assert.Contains(t, out, `<span class="t-room-who">another member</span>`, "without the agent mark")
	assert.Contains(t, out, ">REQ<")
	assert.Contains(t, out, ">SYS<")
	assert.Contains(t, out, "no session is listening")
	assert.Contains(t, out, `hx-post="/tasks/x/room/post"`)
	assert.Contains(t, out, `maxlength="2000"`)
	assert.Contains(t, out, `id="help-room"`)
}

func TestPanel_Empty(t *testing.T) {
	out := render(t, views.NewPanelData("HERO", "/projects/x/room", nil, nil))
	assert.Contains(t, out, "no lines yet")
	assert.NotContains(t, out, "t-roomlog")
}

func TestNewPanelData_DaySeparatorAndMemberCap(t *testing.T) {
	d1 := time.Date(2026, 12, 16, 23, 59, 0, 0, time.UTC)
	lines := []model.Line{
		{ID: bson.NewObjectID(), Author: "a", Text: "x", CreatedAt: d1},
		{ID: bson.NewObjectID(), Author: "a", Text: "y", CreatedAt: d1.Add(time.Minute)},
	}
	var ms []model.Member
	for i := 0; i < 15; i++ {
		ms = append(ms, model.Member{Session: "abcdef123456", Name: "n"})
	}
	d := views.NewPanelData("HERO", "/p", lines, ms)
	assert.Equal(t, "2026-12-16", d.Lines[0].Day)
	assert.Equal(t, "2026-12-17", d.Lines[1].Day)
	assert.Len(t, d.Members, 3)
	assert.Len(t, d.More, 12)
	out := render(t, d)
	assert.Contains(t, out, "+12 more")
	assert.Equal(t, 15, strings.Count(out, `class="t-room-member"`), "the folded ones are on the page")

	out = render(t, views.NewPanelData("DEMO", "/p", nil, ms[:3]))
	assert.NotContains(t, out, "<details", "nothing to open")

	// A long name is cut to one line, so it can be opened; letters count, not bytes.
	out = render(t, views.NewPanelData("DEMO", "/p", nil, []model.Member{{Session: "a", Name: strings.Repeat("ї", 21)}}))
	assert.Contains(t, out, "full names")
	out = render(t, views.NewPanelData("DEMO", "/p", nil, []model.Member{{Session: "a", Name: strings.Repeat("ї", 20)}}))
	assert.NotContains(t, out, "<details")
}

// The panel starts with an empty status host, which CSS hides with :empty;
// any whitespace inside it would show an empty bar.
func TestPanel_StatusHostStartsEmpty(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, views.Panel(views.PanelData{Name: "HERO", Base: "/projects/x/room"}).Render(context.Background(), &b))
	assert.Contains(t, b.String(), `<div id="room-status" role="status" aria-live="polite" aria-atomic="true"></div>`)
}
