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
	runnermodel "iamhero.dev/internal/runner/model"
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
	assert.Equal(t, 1, strings.Count(buf.String(), "data-focus-next"), "only the pending row can be cancelled")
	assert.Contains(t, buf.String(), `datetime="`+at.UTC().Format(time.RFC3339)+`"`)
}

func TestScheduledCard_StartIfNone(t *testing.T) {
	at := utc.Now()
	wait := &model.Reminder{ID: bson.NewObjectID(), At: &at, Enabled: true, StartIfNone: true}
	ran := NewItem(&model.Reminder{ID: bson.NewObjectID(), At: &at, StartIfNone: true, LastStatus: model.StatusStarted + "mac"})
	var buf bytes.Buffer
	require.NoError(t, ScheduledCard(Card{TaskID: bson.NewObjectID().Hex(), Items: []Item{NewItem(wait), ran}, Sessions: []SessionOption{{ID: "s1", Label: "x"}}}).Render(context.Background(), &buf))
	assert.Equal(t, 1, strings.Count(buf.String(), "starts a session if none matches"), "only while it waits")
	assert.Contains(t, buf.String(), `type="checkbox" name="start_if_none" value="1"`)
	assert.NotContains(t, buf.String(), "checked", "off by default")
	assert.Equal(t, "t-s-out", ran.statusClass(), "asked for is not done")
	for status, want := range map[string][3]string{
		"":                              {"pending", "", "t-s-out"},
		"sent to 1234 (by id)":          {"sent to 1234 (by id)", "", "t-s-green"},
		"skipped: no live session: why": {"skipped", "no live session: why", "t-c-gray"},
		"failed: x":                     {"failed", "x", "t-s-red"},
	} {
		it := NewItem(&model.Reminder{LastStatus: status, At: &at})
		assert.Equal(t, want, [3]string{it.Status, it.Detail, it.statusClass()})
	}
}

// A message that started a session says how the session went and links to it.
func TestScheduledCard_StartedSessionShowsItsRun(t *testing.T) {
	at := utc.Now()
	r := &model.Reminder{ID: bson.NewObjectID(), Channel: model.ChannelSession, At: &at, StartIfNone: true, LastStatus: model.StatusStarted + "mac"}
	page := "/runner-sessions/" + r.ID.Hex()
	row := func(run *runnermodel.Run) string {
		var buf bytes.Buffer
		card := Card{TaskID: bson.NewObjectID().Hex(), Items: []Item{NewStartedItem(r, run)}}
		require.NoError(t, ScheduledCard(card).Render(context.Background(), &buf))
		list, _, found := strings.Cut(buf.String(), "help-sched-h")
		require.True(t, found)
		return list
	}
	ended := row(&runnermodel.Run{ID: r.ID, State: runnermodel.RunCleaned, KeeperSession: true, LeaseEpoch: 1})
	assert.Contains(t, ended, "session ended")
	assert.Contains(t, ended, `href="`+page+`"`)
	assert.Contains(t, ended, "on mac")
	assert.NotContains(t, ended, "start requested")

	assert.Contains(t, row(&runnermodel.Run{ID: r.ID, State: runnermodel.RunRunning, LeaseEpoch: 1}), "session running")
	failed := row(&runnermodel.Run{ID: r.ID, State: runnermodel.RunFailed, LeaseEpoch: 1, Reason: "<b>gone</b>"})
	assert.Contains(t, failed, "session failed")
	assert.Contains(t, failed, "&lt;b&gt;gone&lt;/b&gt;", "the reason is text")

	for _, run := range []*runnermodel.Run{nil, {ID: r.ID, State: runnermodel.RunQueued}} {
		waiting := row(run)
		assert.Contains(t, waiting, "start requested")
		assert.NotContains(t, waiting, page)
	}
	others := row((&runnermodel.Run{ID: r.ID, OwnerID: "alice", State: runnermodel.RunCleaned, LeaseEpoch: 1}).SeenBy("bob"))
	assert.Contains(t, others, "session ended")
	assert.NotContains(t, others, page, "another member's session has no link")
}
