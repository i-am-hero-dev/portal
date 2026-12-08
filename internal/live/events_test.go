package live

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/utc"
)

const hexID = "65f1a2b3c4d5e6f708192a3b"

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
		}, []Message{{Event: EventGTDChanged}, {Event: EventTaskChanged, Data: hexID}, {Event: EventRunChanged, Data: hexID}}},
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
