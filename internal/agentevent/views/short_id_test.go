package views_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/views"
)

// Sessions of one name are told apart by the id on their lines, also when the ids
// start alike: Codex and Pi ids by the program, those of Codex by the time too.
func TestSessions_OfOneNameAreToldApartByID(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	want := map[string]string{
		"codex-01999f2a-1111-7000-8000-00000000a1b2": "codex …0000a1b2",
		"codex-01999f2a-1111-7000-8000-00000000c3d4": "codex …0000c3d4",
		"pi-01999f2a-1111-7000-8000-00000000e5f6":    "pi …0000e5f6",
		"01999f2a-1111-7000-8000-000000001122":       "…00001122",
		"1f0c2a34-0000-4000-8000-000000000001":       "1f0c2a34",
		"codex-0199-ab":                              "codex 0199-ab",
		"codex-0199-cd":                              "codex 0199-cd",
	}
	row := func(id, name string) views.AllSessionRow {
		return views.AllSessionRow{BoardRow: model.BoardRow{SessionRow: model.SessionRow{
			Session: model.Session{SessionID: id, Title: name, CreatedAt: now.Add(-time.Hour), LastEventAt: now}, Estimate: model.EstimateActive,
		}}}
	}
	v := views.AllSessionsView{Now: now, Project: "DEMO"}
	for id := range want {
		v.Rows = append(v.Rows, row(id, "Fix the import"))
	}
	v.Rows = append(v.Rows, row("5a5a5a5a-0000-4000-8000-000000000009", "A name of its own"))
	var panel bytes.Buffer
	require.NoError(t, views.Sessions(views.SessionsView{ProjectID: "abc", ProjectKey: "DEMO", Recent: v.LastHour(), Now: now}).Render(context.Background(), &panel))
	list := render(t, &v)
	for id, short := range want {
		shown := `title="` + id + `">` + short + `</span>`
		assert.Equal(t, 1, strings.Count(panel.String(), shown), "panel: %s", id)
		assert.Equal(t, 1, strings.Count(list, shown), "list: %s", id)
	}
	assert.NotContains(t, list, ">5a5a5a5a</span>", "a name of its own needs no id on the list")
}
