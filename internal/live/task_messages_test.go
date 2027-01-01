package live

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"

	eventmodel "iamhero.dev/internal/event/model"
)

func TestTaskPanels(t *testing.T) {
	for _, tc := range []struct {
		name  string
		topic string
		data  json.RawMessage
		hints []string
		want  []string
	}{
		{name: "note", topic: "task.comment.created", data: json.RawMessage(`{"type":"note"}`), want: []string{PanelComments, "activity"}},
		{name: "review", topic: "task.comment.created", data: json.RawMessage(`{"type":"review"}`), want: []string{PanelComments, "activity", "head"}},
		{name: "question", topic: "task.updated", hints: []string{"questions"}, want: []string{"questions", "head"}},
		{name: "production check", topic: "task.updated", hints: []string{"scenarios"}, want: []string{"scenarios", "head"}},
		{name: "report", topic: "task.comment.created", data: json.RawMessage(`{"type":"report"}`), want: []string{PanelComments, "activity", "head", "report", "scenarios", "spend"}},
		{name: "progress", topic: "task.comment.created", data: json.RawMessage(`{"type":"progress"}`), want: []string{PanelComments, "activity", "agentnotes"}},
		{name: "blocker", topic: "task.comment.created", data: json.RawMessage(`{"type":"blocker"}`), want: []string{PanelComments, "activity", "agentnotes"}},
		{name: "deleted report", topic: "task.comment.deleted", data: json.RawMessage(`{"type":"report"}`), want: []string{PanelComments, "activity", "head", "report", "scenarios", "spend"}},
		{name: "references", topic: "task.reference.removed", want: []string{PanelRelated, "activity"}},
		{name: "delivery", topic: DeliveryChangedTopic, want: []string{PanelDelivery, "report", "questions"}},
		{name: "deploy", topic: DeliveryChangedTopic, data: json.RawMessage(`{"deployed":"true"}`), want: []string{PanelDelivery, "report", "head"}},
		{name: "reminder", topic: ReminderChangedTopic, want: []string{"reminders"}},
		{name: "claim", topic: "task.claimed", want: []string{"head", "activity", "liveness", "history"}},
		{name: "release", topic: "task.released", want: []string{"head", "activity", "liveness", "history"}},
		{name: "typed update", topic: "task.updated", hints: []string{"source", "head"}, want: []string{"source", "head"}},
		{name: "legacy update", topic: "task.updated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := eventmodel.Event{EventType: tc.topic, Data: tc.data}
			event.Meta.TaskPanels = tc.hints
			assert.Equal(t, tc.want, taskPanels(&event))
		})
	}
}

// A row says what a reviewed task waits for, so a review and a report wake the
// lists; the other comments still do not.
func TestReviewsAndReportsWakeTheLists(t *testing.T) {
	for kind, want := range map[string]bool{"review": true, "report": true, "note": false, "progress": false} {
		for _, topic := range []string{"task.comment.created", "task.comment.deleted"} {
			got := gtdMessages(&eventmodel.Event{EventType: topic, Data: json.RawMessage(`{"type":"` + kind + `"}`)})
			assert.Equal(t, want, len(got) == 1, topic+" "+kind)
		}
	}
}

// A deploy ends the hold of a task that waited for it; a check of its PR does not.
func TestADeployWakesTheLists(t *testing.T) {
	for data, want := range map[string]int{`{"taskID":"x","deployed":"true"}`: 1, `{"taskID":"x"}`: 0} {
		assert.Len(t, gtdMessages(&eventmodel.Event{EventType: DeliveryChangedTopic, Data: json.RawMessage(data)}), want, data)
	}
}
