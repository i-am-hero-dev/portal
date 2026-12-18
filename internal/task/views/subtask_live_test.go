package views_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/utc"
)

func TestSubtaskRowShowsClaimAndLive(t *testing.T) {
	live := views.LivenessView{State: "active", Glyph: "●", Text: "agent active just now"}
	items := []views.TaskItem{
		{ID: "a", Key: "HERO-1", Title: "one", Status: "todo", ClaimedBy: "claude", ClaimIsAgent: true, Live: &live},
		{ID: "b", Key: "HERO-2", Title: "two", Status: "todo"},
	}
	var buf bytes.Buffer
	require.NoError(t, views.SubtaskList("p", items).Render(context.Background(), &buf))
	out := buf.String()
	assert.Contains(t, out, "claude")
	assert.Contains(t, out, "◆")
	assert.Contains(t, out, "t-live-active")
	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte("t-live-active")), "only the claimed row has the live mark")
}

func TestSubSessionsCarryKey(t *testing.T) {
	rows := views.SubSessions("sub1", "HERO-9", []model.SessionSummary{{SessionID: "s1", StartedAt: utc.Now(), LastAt: utc.Now()}}, utc.Now())
	require.Len(t, rows, 1)
	assert.Equal(t, "HERO-9", rows[0].SubKey)
	assert.Equal(t, "sub1", rows[0].TaskID)
}

// A done subtask carries the done class so it reads like a done row in the
// lists (dim, struck through); an open one does not.
func TestSubtaskList_DoneSubtaskIsMarked(t *testing.T) {
	items := []views.TaskItem{{ID: "a", Key: "T-1", Title: "open one", Status: "todo"}, {ID: "b", Key: "T-2", Title: "done one", Status: "done"}}
	var buf bytes.Buffer
	require.NoError(t, views.SubtaskList("p", items).Render(context.Background(), &buf))
	require.Equal(t, 1, strings.Count(buf.String(), "t-sub-done"), "only the done subtask is marked")
}
