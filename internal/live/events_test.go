package live

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/utc"
)

const (
	hexID     = "65f1a2b3c4d5e6f708192a3b"
	parentHex = "65f1a2b3c4d5e6f708192a3c"
)

func evt(t *testing.T, typ string, data any) *eventmodel.Event {
	t.Helper()
	e, err := eventmodel.NewEvent(typ, "tenant-1", "test", data)
	require.NoError(t, err)
	return e
}

func TestMapEvent(t *testing.T) {
	tests := []struct {
		name string
		evt  func() *eventmodel.Event
		want []Message
	}{
		{
			"task payload uses id", func() *eventmodel.Event { return evt(t, "task.updated", map[string]string{"id": hexID}) },
			[]Message{{Event: EventGTDChanged}, {Event: EventTaskChanged, Data: hexID}},
		},
		{"comment payload uses taskID", func() *eventmodel.Event {
			return evt(t, "task.comment.created", map[string]string{"taskID": hexID, "commentID": "x"})
		}, []Message{{Event: EventTaskPanel, Data: hexID + " comments"}, {Event: EventTaskPanel, Data: hexID + " activity"}}},
		{"reference names the related tab", func() *eventmodel.Event {
			return evt(t, "task.reference.added", map[string]string{"taskID": hexID})
		}, []Message{{Event: EventTaskPanel, Data: hexID + " related"}, {Event: EventTaskPanel, Data: hexID + " activity"}}},
		{"a delivery change names the delivery line", func() *eventmodel.Event {
			return evt(t, DeliveryChangedTopic, map[string]string{"taskID": hexID})
		}, []Message{{Event: EventTaskPanel, Data: hexID + " delivery"}, {Event: EventTaskPanel, Data: hexID + " report"}, {Event: EventTaskPanel, Data: hexID + " questions"}}},
		{"a child task names its parent's subtasks", func() *eventmodel.Event {
			return evt(t, "task.updated", map[string]string{"id": hexID, "parentTaskID": parentHex})
		}, []Message{{Event: EventGTDChanged}, {Event: EventTaskChanged, Data: hexID}, {Event: EventTaskPanel, Data: parentHex + " subtasks"}}},
		{"a non-hex parent id is ignored", func() *eventmodel.Event {
			return evt(t, "task.updated", map[string]string{"id": hexID, "parentTaskID": "x\nevent: evil"})
		}, []Message{{Event: EventGTDChanged}, {Event: EventTaskChanged, Data: hexID}}},
		{
			"thought only moves counts", func() *eventmodel.Event { return evt(t, "thought.created", map[string]string{"id": hexID}) },
			[]Message{{Event: EventGTDChanged}},
		},
		{"non-hex id is never put in an event name", func() *eventmodel.Event {
			return evt(t, "task.updated", map[string]string{"id": "x\nevent: evil"})
		}, []Message{{Event: EventGTDChanged}}},
		{"unknown topic", func() *eventmodel.Event { return evt(t, "billing.changed", map[string]string{"id": hexID}) }, nil},
		{"stale replay", func() *eventmodel.Event {
			e := evt(t, "task.updated", map[string]string{"id": hexID})
			e.Timestamp = utc.Now().Add(-time.Hour)
			return e
		}, nil},
		{"nil", func() *eventmodel.Event { return nil }, nil},
		{"a run changed in the waiter", func() *eventmodel.Event {
			return evt(t, RunChangedTopic, map[string]string{"taskID": hexID})
		}, []Message{{Event: EventGTDChanged}, {Event: EventRunChanged, Data: hexID}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, MapEvent(tc.evt()))
		})
	}
}

func TestHub_Handle_PublishesToEventTenantOnly(t *testing.T) {
	h := NewHub(0, 0, nil)
	own, _ := h.Subscribe("tenant-1")
	other, _ := h.Subscribe("tenant-2")

	h.Handle(evt(t, "task.updated", map[string]string{"id": hexID}))

	assert.Equal(t, EventGTDChanged, recv(t, own).Event)
	assert.Equal(t, Message{Event: EventTaskChanged, Data: hexID}, recv(t, own))
	assert.Empty(t, other.C)
}

func TestMapEvent_RoomLine(t *testing.T) {
	// A room line moves only the room panels: no gtd-changed, no task id.
	got := MapEvent(evt(t, RoomLineTopic, map[string]string{"room": "HERO-12"}))
	assert.Equal(t, []Message{{Event: EventRoomLine, Data: "HERO-12"}}, got)
	got = MapEvent(evt(t, RoomLineTopic, map[string]string{"room": "HERO"}))
	assert.Equal(t, []Message{{Event: EventRoomLine, Data: "HERO"}}, got)
	// The name ends up in an SSE frame and a browser event name: odd shapes are dropped.
	for _, bad := range []string{"", "hero-12", "HERO-12\nevent: x", "HERO 12", "1HERO", "HERO-", "HERO-12-3"} {
		assert.Empty(t, MapEvent(evt(t, RoomLineTopic, map[string]string{"room": bad})), bad)
	}
}

func TestMapEvent_WALEntry(t *testing.T) {
	// A WAL entry moves only the project's WAL page: no gtd-changed, no task id.
	got := MapEvent(evt(t, WALEntryTopic, map[string]string{"project": "HERO"}))
	assert.Equal(t, []Message{{Event: EventWALEntry, Data: "HERO"}}, got)
	// The key ends up in an SSE frame and a browser event name: odd shapes are dropped.
	for _, bad := range []string{"", "hero", "HERO-12", "HERO\nevent: x", "HERO 1"} {
		assert.Empty(t, MapEvent(evt(t, WALEntryTopic, map[string]string{"project": bad})), bad)
	}
}

func TestMapEvent_TargetedTaskUpdate(t *testing.T) {
	e := evt(t, "task.updated", map[string]string{"id": hexID})
	e.Meta.TaskPanels = []string{"head", "history", "head", "bad panel"}
	assert.Equal(t, []Message{
		{Event: EventGTDChanged},
		{Event: EventTaskPanel, Data: hexID + " head"},
		{Event: EventTaskPanel, Data: hexID + " history"},
	}, MapEvent(e))
}

func TestMapEvent_SpendWakesOnlyTheChart(t *testing.T) {
	const id = "65f0c0a1b2c3d4e5f6a7b8c9"
	got := MapEvent(evt(t, SpendChangedTopic, map[string]string{"projectID": id}))
	assert.Equal(t, []Message{{Event: EventSpendChanged, Data: id}}, got)
	assert.Empty(t, MapEvent(evt(t, SpendChangedTopic, map[string]string{"projectID": "x y"})))
	assert.Equal(t, []Message{{Event: EventTiersChanged, Data: id}}, MapEvent(evt(t, TiersChangedTopic, map[string]string{"projectID": id})))
	assert.Equal(t, []Message{{Event: EventReleaseChanged, Data: id}}, MapEvent(evt(t, ReleaseChangedTopic, map[string]string{"projectID": id})))
	assert.Equal(t, []Message{{Event: EventOrchestratorChanged, Data: id}}, MapEvent(evt(t, OrchestratorChangedTopic, map[string]string{"projectID": id})))
	assert.Equal(t, []Message{{Event: EventRoutesChanged, Data: id}}, MapEvent(evt(t, RoutesChangedTopic, map[string]string{"projectID": id})))
	assert.Equal(t, []Message{{Event: EventScanChanged, Data: id}}, MapEvent(evt(t, ScanChangedTopic, map[string]string{"projectID": id})))
}

func TestMapEvent_ProjectWakesItsPageAndTheList(t *testing.T) {
	const id = "65f0c0a1b2c3d4e5f6a7b8c9"
	for _, topic := range []string{"project.updated", "project.reviewed", "project.workflow.updated"} {
		assert.Contains(t, MapEvent(evt(t, topic, map[string]string{"id": id})), Message{Event: EventProjectChanged, Data: id}, topic)
	}
	assert.Equal(t, []Message{{Event: EventGTDChanged}}, MapEvent(evt(t, "project.updated", map[string]string{"id": "x y"})))
	// The page of a deleted project has nothing to fetch, only the list has.
	assert.Contains(t, MapEvent(evt(t, "project.deleted", map[string]string{"id": id})), Message{Event: EventProjectChanged})
	assert.NotContains(t, MapEvent(evt(t, "task.updated", map[string]string{"id": id})), Message{Event: EventProjectChanged, Data: id})
}
