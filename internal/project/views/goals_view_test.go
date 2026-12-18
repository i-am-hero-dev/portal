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

	"iamhero.dev/internal/project/model"
)

func TestNewGoalsData_DiffAgainstPreviousVersion(t *testing.T) {
	p := &model.Project{ID: bson.NewObjectID(), Key: "DEMO", PRD: "a\nB\nc"}
	at := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	versions := []*model.PRDVersion{ // newest first, as storage returns them
		{Text: "a\nB\nc", AuthorType: "user", Reason: "focus", ChangedAt: at},
		{Text: "a\nb\nc", AuthorName: "owner", ChangedAt: at.Add(-time.Hour)},
	}
	d := NewGoalsData(p, versions, false)
	require.Len(t, d.Versions, 2)
	assert.Equal(t, 1, d.Versions[0].Added)
	assert.Equal(t, 1, d.Versions[0].Removed)
	assert.Equal(t, "user", d.Versions[0].Author)
	// The oldest version is diffed against an empty PRD: all lines added.
	assert.Equal(t, 3, d.Versions[1].Added)
	assert.Equal(t, "owner", d.Versions[1].Author)
}

func TestNewGoalsData_EmptyPRDStartsFromTemplate(t *testing.T) {
	d := NewGoalsData(&model.Project{ID: bson.NewObjectID()}, nil, true)
	assert.Equal(t, PRDTemplate, d.EditText)
}

func TestFoldRows_LongUnchangedRunFolds(t *testing.T) {
	prev := strings.Repeat("same\n", 20) + "old"
	next := strings.Repeat("same\n", 20) + "new"
	d := NewGoalsData(&model.Project{ID: bson.NewObjectID()}, []*model.PRDVersion{{Text: next}, {Text: prev}}, false)
	rows := d.Versions[0].Rows
	require.NotEmpty(t, rows)
	assert.Equal(t, "…", rows[0].Mark)
	assert.Equal(t, "18 unchanged lines", rows[0].Text)
	assert.Len(t, rows, 5) // fold, 2 context lines, removed, added
}

// The PRD and version reasons are rendered as markdown/escaped text, never
// as live markup.
func TestGoalsPage_EscapesPayloads(t *testing.T) {
	payload := "<img src=x onerror=alert(1)> <script>alert(1)</script> [x](javascript:alert(1))"
	p := &model.Project{ID: bson.NewObjectID(), Key: "DEMO", Name: "Comics", PRD: payload}
	versions := []*model.PRDVersion{{Text: payload, Reason: payload, AuthorType: "user"}}
	var buf bytes.Buffer
	require.NoError(t, GoalsPage(NewGoalsData(p, versions, false)).Render(context.Background(), &buf))
	out := buf.String()
	assert.NotContains(t, out, "<img src=x")
	assert.NotContains(t, out, "<script>alert")
	assert.NotContains(t, out, `href="javascript:`)
}

func TestGoalsPage_DraftPanel(t *testing.T) {
	payload := "<img src=x onerror=alert(1)>"
	p := &model.Project{ID: bson.NewObjectID(), Key: "DEMO", Name: "Comics", PRD: "## Why\nold",
		PRDDraft: &model.PRDDraft{Text: "## Why\nnew", Note: payload, AuthorName: "goals interview", AuthorType: "agent"}}
	d := NewGoalsData(p, nil, false)
	require.NotNil(t, d.Draft)
	assert.Equal(t, 1, d.Draft.Added)
	assert.Equal(t, 1, d.Draft.Removed)

	var buf bytes.Buffer
	require.NoError(t, GoalsPage(d).Render(context.Background(), &buf))
	out := buf.String()
	assert.Contains(t, out, "/goals/draft/accept")
	assert.Contains(t, out, "/goals/draft/reject")
	assert.Contains(t, out, "goals interview")
	assert.NotContains(t, out, "<img src=x")

	// The editor hides the draft panel, so the owner edits without it.
	buf.Reset()
	require.NoError(t, GoalsPage(NewGoalsData(p, nil, true)).Render(context.Background(), &buf))
	assert.NotContains(t, buf.String(), "/goals/draft/accept")
}
