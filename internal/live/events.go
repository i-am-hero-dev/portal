package live

import (
	"encoding/json"
	"time"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/utc"
)

// SSE event names the page understands (static/js/app.js re-fires them as
// DOM events on <body>, suffixed with the task id for the per-task ones).
const (
	// EventTaskChanged: a task or its comments/references changed; Data is the task id.
	EventTaskChanged = "task-changed"
	// EventGTDChanged: counts and lists may differ (sidebar, list pages).
	EventGTDChanged = "gtd-changed"
	// EventAgentActivity: an agent session stored an event for the task.
	EventAgentActivity = "agent-activity"
	// EventRunChanged: an agent run of the task (Data) changed state, so
	// the task page's runs line re-fetches (HERO-160).
	EventRunChanged = "run-changed"
	// EventRunLog: a run of the task (Data) stored new output, so the task
	// page's log tail re-fetches (HERO-167). Apart from run-changed because
	// output arrives every few seconds and must not reload the runs line.
	EventRunLog = "run-log"
	// EventFeedbackChanged: a feedback report was sent, got screenshots or
	// a reply; the feedback page re-fetches its list (HERO-320). No data.
	EventFeedbackChanged = "feedback-changed"
)

// Topics are the domain events that move live cards. The names match what
// the services publish (internal/task/service, internal/thought/service).
var Topics = []string{
	"task.created", "task.updated", "task.completed", "task.deleted",
	"task.claimed", "task.released",
	"task.comment.created", "task.comment.deleted",
	"task.reference.added", "task.reference.removed",
	"thought.created",
	// RunChangedTopic: the waiter ended or requeued a run (HERO-160 review).
	RunChangedTopic,
}

// RunChangedTopic is published by the run workflow's activities (another
// process than the hub) when they change a run; open task pages refresh
// its runs line.
const RunChangedTopic = "task.run.changed"

// maxEventAge drops events that arrive long after they happened: a fresh
// consumer group replays the Redis stream from the start, and an hour-old
// event must not make every open page refetch.
const maxEventAge = time.Minute

// MapEvent turns a domain event into the SSE messages it causes: always
// gtd-changed (counts), plus task-changed with the task id when the payload
// names one. Unknown, stale or malformed events map to nothing.
func MapEvent(evt *eventmodel.Event) []Message {
	if evt == nil || evt.TenantID == "" || !known(evt.EventType) {
		return nil
	}
	if utc.Now().Sub(evt.Timestamp) > maxEventAge {
		return nil
	}
	out := []Message{{Event: EventGTDChanged}}
	if id := taskID(evt); id != "" {
		out = append(out, Message{Event: EventTaskChanged, Data: id})
		if evt.EventType == RunChangedTopic {
			out = append(out, Message{Event: EventRunChanged, Data: id})
		}
	}
	return out
}

// Handle is the event.HandlerFunc body: it never fails, so Watermill does
// not redeliver a push that nobody is waiting for.
func (h *Hub) Handle(evt *eventmodel.Event) {
	for _, m := range MapEvent(evt) {
		h.Publish(evt.TenantID, m)
	}
}

func known(t string) bool {
	for _, k := range Topics {
		if k == t {
			return true
		}
	}
	return false
}

// taskID reads the task id from the two payload shapes services publish:
// the whole task (field "id") or a small map ("taskID"). Anything that is
// not a 24-char hex id is ignored, so the value is safe in an event name.
func taskID(evt *eventmodel.Event) string {
	if len(evt.EventType) < 5 || evt.EventType[:5] != "task." {
		return ""
	}
	var p struct {
		ID     string `json:"id"`
		TaskID string `json:"taskID"`
	}
	if err := json.Unmarshal(evt.Data, &p); err != nil {
		return ""
	}
	for _, id := range []string{p.TaskID, p.ID} {
		if isHexID(id) {
			return id
		}
	}
	return ""
}

func isHexID(s string) bool {
	if len(s) != 24 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}
