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

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/pkg/utc"
)

// Session names and message texts are written by agents: they must come out
// as text, never as live markup.
func TestScheduledCard_EscapesAgentText(t *testing.T) {
	payload := `<img src=x onerror=alert(1)>`
	at := utc.Now()
	r := &model.Reminder{
		ID: bson.NewObjectID(), Channel: model.ChannelSession, At: &at, Enabled: true,
		SessionName: payload, Message: "<script>alert(1)</script> [x](javascript:alert(1))", LastStatus: payload,
	}
	card := Card{
		TaskID: bson.NewObjectID().Hex(), Items: []Item{NewItem(r)},
		Sessions: []SessionOption{{ID: "s1", Label: SessionLabel(&eventmodel.Session{SessionID: "s1", Title: payload, Cwd: payload})}},
	}
	var buf bytes.Buffer
	require.NoError(t, ScheduledCard(card).Render(context.Background(), &buf))
	html := buf.String()

	assert.NotContains(t, html, "<img src=x")
	assert.NotContains(t, html, "<script>alert")
	assert.Contains(t, html, "&lt;img src=x onerror=alert(1)&gt;")
	assert.Contains(t, html, "&lt;script&gt;")
	assert.NotContains(t, html, `href="javascript:`)
	assert.Contains(t, html, "Scheduled messages")
	assert.Contains(t, html, `data-dialog-open="help-sched"`, "help sheet button")
}

func TestScheduledCard_EmptyAndNoSessions(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, ScheduledCard(Card{TaskID: bson.NewObjectID().Hex()}).Render(context.Background(), &buf))
	assert.Contains(t, buf.String(), "nothing scheduled")
	assert.Contains(t, buf.String(), "no session with a live channel")
	assert.NotContains(t, buf.String(), `name="text"`, "no form without a session")
}

func TestScheduledCard_RowsAndLabels(t *testing.T) {
	at := utc.Now()
	done := &model.Reminder{ID: bson.NewObjectID(), Channel: model.ChannelSession, At: &at, Enabled: false, LastStatus: model.StatusSent}
	open := &model.Reminder{ID: bson.NewObjectID(), Channel: model.ChannelSession, At: &at, Enabled: true}
	long := SessionLabel(&eventmodel.Session{SessionID: "s1", Title: strings.Repeat("я", 500), Machine: "mac", Cwd: "/w/app"})
	assert.LessOrEqual(t, len([]rune(long)), 80)
	assert.Contains(t, long, "… · mac · app", "suffix survives the cut")

	opts := []SessionOption{{ID: "abcd1", Label: "x"}, {ID: "efgh2", Label: "x"}, {ID: "ijkl3", Label: "y"}}
	UniqueLabels(opts)
	assert.Equal(t, []string{"x · abcd", "x · efgh", "y"}, []string{opts[0].Label, opts[1].Label, opts[2].Label})

	var buf bytes.Buffer
	require.NoError(t, ScheduledCard(Card{TaskID: bson.NewObjectID().Hex(), Items: []Item{NewItem(done), NewItem(open)}, Sessions: opts}).Render(context.Background(), &buf))
	assert.Equal(t, 1, strings.Count(buf.String(), "data-focus-after"), "only the pending row can be cancelled")
	assert.Contains(t, buf.String(), `datetime="`+at.UTC().Format(time.RFC3339)+`"`)
}
