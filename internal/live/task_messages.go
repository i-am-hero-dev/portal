package live

import (
	"encoding/json"
	"slices"

	eventmodel "iamhero.dev/internal/event/model"
)

// gtdMessages wakes workspace views for topics that may affect their data. Of
// the comments only reviews and reports do: a row says what a reviewed task
// waits for.
func gtdMessages(evt *eventmodel.Event) []Message {
	switch evt.EventType {
	case "task.comment.created", "task.comment.deleted":
		if movesReview(commentType(evt)) {
			return []Message{{Event: EventGTDChanged}}
		}
		return nil
	case DeliveryChangedTopic:
		if deployed(evt) {
			return []Message{{Event: EventGTDChanged}}
		}
		return nil
	case "task.reference.added", "task.reference.removed", ReminderChangedTopic:
		return nil
	default:
		return []Message{{Event: EventGTDChanged}}
	}
}

// taskMessages builds scoped fragment pushes or the broad legacy fallback.
func taskMessages(evt *eventmodel.Event, id string) []Message {
	if evt.EventType == RunChangedTopic {
		return []Message{{Event: EventRunChanged, Data: id}}
	}
	panels := taskPanels(evt)
	if len(panels) == 0 {
		return []Message{{Event: EventTaskChanged, Data: id}}
	}
	var out []Message
	for _, panel := range panels {
		if panelNameValid(panel) && !slices.Contains(out, Message{Event: EventTaskPanel, Data: id + " " + panel}) {
			out = append(out, panelMessage(id, panel))
		}
	}
	return out
}

// deployed reports whether a delivery change is a deploy, which ends the hold
// of a task that waited for it.
func deployed(evt *eventmodel.Event) bool {
	var p struct {
		Deployed string `json:"deployed"`
	}
	return json.Unmarshal(evt.Data, &p) == nil && p.Deployed != ""
}

// taskPanels maps domain topics and their metadata to task fragments.
func taskPanels(evt *eventmodel.Event) []string {
	switch evt.EventType {
	case "task.comment.created", "task.comment.deleted":
		panels := []string{PanelComments, "activity"}
		kind := commentType(evt)
		if movesReview(kind) {
			panels = append(panels, "head")
		}
		switch kind {
		case "report":
			panels = append(panels, "report", "scenarios", "spend")
		case "progress", "blocker":
			panels = append(panels, "agentnotes")
		}
		return panels
	case "task.reference.added", "task.reference.removed":
		return []string{PanelRelated, "activity"}
	case DeliveryChangedTopic:
		if deployed(evt) {
			return []string{PanelDelivery, "report", "head"}
		}
		return []string{PanelDelivery, "report", "questions"} // a conflict changes what can be accepted
	case ReminderChangedTopic:
		return []string{"reminders"}
	case "task.claimed", "task.released":
		return []string{"head", "activity", "liveness", "history"} // head: a claim ends the "handed to" row
	default:
		panels := evt.Meta.TaskPanels
		// The head names a question or a production check the task waits for.
		if slices.Contains(panels, "questions") || slices.Contains(panels, "scenarios") {
			panels = append(slices.Clone(panels), "head")
		}
		return panels
	}
}

// commentType is the type of the comment an event is about, "" when unknown.
func commentType(evt *eventmodel.Event) string {
	var payload struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(evt.Data, &payload)
	return payload.Type
}

// movesReview: a comment of this type can change what a task in review waits for.
func movesReview(commentType string) bool { return commentType == "review" || commentType == "report" }

// panelNameValid checks a fragment name before it becomes part of a DOM event.
func panelNameValid(panel string) bool {
	if panel == "" || len(panel) > 20 {
		return false
	}
	for _, r := range panel {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	return true
}

// panelMessage encodes the task and fragment in a task-panel push.
func panelMessage(id, panel string) Message {
	return Message{Event: EventTaskPanel, Data: id + " " + panel}
}

// TaskPanel publishes a named fragment update for one task.
func (h *Hub) TaskPanel(tenantID, id, panel string) {
	if isHexID(id) && panelNameValid(panel) {
		h.Publish(tenantID, panelMessage(id, panel))
	}
}
