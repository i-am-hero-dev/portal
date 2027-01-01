package live

import (
	"encoding/json"
	"time"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/utc"
)

// SSE event names the page understands (static/js/app.js re-fires them as
// DOM events on <body>, suffixed with the task id for the per-task ones).
const (
	// EventTaskChanged is a compatibility fallback for task events without panel information.
	EventTaskChanged = "task-changed"
	// EventGTDChanged: counts and lists may differ (sidebar, list pages).
	EventGTDChanged = "gtd-changed"
	// EventCounts: the sidebar badges; Data is a JSON object of numbers. Sent
	// by the stream itself after a change and at a time boundary, not by the
	// hub (it differs per session: area scope, focus).
	EventCounts = "counts"
	// EventAgentActivity: an agent session stored an event for the task.
	EventAgentActivity = "agent-activity"
	// EventRunChanged: an agent run of the task (Data) changed state, so
	// the task page's runs line re-fetches (HERO-160).
	EventRunChanged = "run-changed"
	// EventSessionChanged wakes followers of a task after durable publication.
	EventSessionChanged = "session-changed"
	// EventRunLog: a run of the task (Data) stored new output, so the task
	// page's log tail re-fetches (HERO-167). Apart from run-changed because
	// output arrives every few seconds and must not reload the runs line.
	EventRunLog = "run-log"
	// EventFeedbackChanged: a feedback report was sent, got screenshots or
	// a reply; the feedback page re-fetches its list (HERO-320). No data.
	EventFeedbackChanged = "feedback-changed"
	// EventTaskPanel: one named part of a task page changed. Data is
	// "<task id> <panel>"; app.js re-fires it as body event
	// "task-panel-<panel>-<id>". It lets a part that a plain task-changed
	// would refresh needlessly (comments, references, subtasks) wake only
	// on its own change.
	EventTaskPanel = "task-panel"
	// EventRoomLine: a line was said in a room; Data is the room name
	// ("HERO" or "HERO-12"). app.js re-fires it as body event
	// "room-line-<name>", which the room panels of the task and project page
	// listen to.
	EventRoomLine = "room-line"
	// EventWALEntry: an entry was appended to a project's WAL; Data is the
	// project key ("HERO"). app.js re-fires it as body event
	// "wal-entry-<KEY>", which the project's WAL page listens to.
	EventWALEntry = "wal-entry"
	// EventSpendChanged: the spend by hour of a project (Data is its id)
	// changed. app.js re-fires it as body event "spend-changed-<id>", which the
	// spend chart of the project page listens to.
	EventSpendChanged = "spend-changed"
	// EventTiersChanged: what is known of a project's tier file changed (Data is
	// the project's id). app.js re-fires it as body event "tiers-changed-<id>".
	EventTiersChanged = "tiers-changed"
)

// Panel names carried by EventTaskPanel. The JS side accepts only
// lower-case letters, so a name is safe inside an event name.
const (
	PanelComments = "comments" // the Comments tab
	PanelRelated  = "related"  // the Related (references) tab
	PanelSubtasks = "subtasks" // the Subtasks section of the parent
	PanelDelivery = "delivery" // the Delivery line of the task head
)

// Topics are the domain events that move live cards. The names match what
// the services publish (internal/task/service, internal/thought/service).
var Topics = []string{
	"task.created", "task.updated", "task.completed", "task.deleted",
	"task.claimed", "task.released",
	"task.comment.created", "task.comment.deleted",
	"task.reference.added", "task.reference.removed",
	"thought.created", "thought.updated", "thought.crystallized", "thought.deleted",
	// Changes that move a sidebar count without touching a task:
	// an assignee, a project's status, area or review date, the inbox.
	"task.assigned",
	"project.created", "project.updated", "project.deleted", "project.reviewed", "project.workflow.updated",
	// RunChangedTopic: the waiter ended or requeued a run (HERO-160 review).
	RunChangedTopic,
	ReminderChangedTopic,
	// DeliveryChangedTopic: a task's delivery record changed.
	DeliveryChangedTopic,
	// RoomLineTopic: a line was stored in a room.
	RoomLineTopic,
	// WALEntryTopic: an entry was appended to a project's WAL.
	WALEntryTopic,
	// SpendChangedTopic: the waiter summed new spend of a project.
	SpendChangedTopic,
	// TiersChangedTopic: the waiter read a project's tier file.
	TiersChangedTopic,
	// Which commit of a project may ship; the orchestrator settings of a project.
	ReleaseChangedTopic, OrchestratorChangedTopic, RoutesChangedTopic, ScanChangedTopic,
	// SearchReadyTopic: a search query's meaning ranking was stored.
	SearchReadyTopic, SettingsTestReadyTopic, SettingsListTopic,
}

// WALEntryTopic is published by the WAL service when an entry is stored (the
// payload names the project as "project"). Like a room line it moves only
// its own page, so it does not cause gtd-changed.
const WALEntryTopic = "wal.entry"

// RoomLineTopic is published by the room service when a line is stored (the
// payload names the room as "room"). It moves only the room panels, so it
// does not cause gtd-changed like the task topics do.
const RoomLineTopic = "room.line"

// DeliveryChangedTopic is published by the delivery service when a GitHub
// event or a deploy marker changes the delivery record of a task (the
// payload names it as "taskID"). Nothing else tells an open task page that
// the Delivery line moved, because the record is not part of the task.
const DeliveryChangedTopic = "task.delivery.changed"

// RunChangedTopic is published by the run workflow's activities (another
// process than the hub) when they change a run; open task pages refresh
// its runs line.
const RunChangedTopic = "task.run.changed"

// ReminderChangedTopic refreshes the scheduled-messages card.
const ReminderChangedTopic = "task.reminder.changed"

// maxEventAge drops events that arrive long after they happened: a fresh
// consumer group replays the Redis stream from the start, and an hour-old
// event must not make every open page refetch.
const maxEventAge = time.Minute

// MapEvent translates a domain event into the SSE messages for the
// affected views. Unknown or stale events map to nothing.
func MapEvent(evt *eventmodel.Event) []Message {
	if evt == nil || evt.TenantID == "" || !known(evt.EventType) {
		return nil
	}
	if utc.Now().Sub(evt.Timestamp) > maxEventAge {
		return nil
	}
	switch evt.EventType {
	case RoomLineTopic:
		return roomMessages(evt)
	case WALEntryTopic:
		return walMessages(evt)
	case SpendChangedTopic, TiersChangedTopic, ReleaseChangedTopic, OrchestratorChangedTopic, RoutesChangedTopic, ScanChangedTopic:
		return projectMessages(evt)
	case SearchReadyTopic:
		return searchMessages(evt)
	case SettingsTestReadyTopic, SettingsListTopic:
		return settingsMessages(evt)
	}
	out := append(gtdMessages(evt), changedProject(evt)...)
	if id := taskID(evt); id != "" {
		out = append(out, taskMessages(evt, id)...)

		// A child task that changes (or is added or removed) changes its
		// parent's Subtasks section, which the child's own event does not name.
		if parent := parentID(evt); parent != "" {
			out = append(out, Message{Event: EventTaskPanel, Data: parent + " " + PanelSubtasks})
		}
	}
	return out
}

// validRoomName reports whether a room name is a normalized project or task
// key: "HERO" or "HERO-12". Checked before the name goes into an SSE frame
// and, in the browser, into an event name.
func validRoomName(name string) bool { return taskkey.ValidProject(name) || taskkey.Valid(name) }

// roomMessages maps a room line event to its one room-line message; a
// payload without a well-formed room name maps to nothing.
func roomMessages(evt *eventmodel.Event) []Message {
	var p struct {
		Room string `json:"room"`
	}
	if err := json.Unmarshal(evt.Data, &p); err != nil || !validRoomName(p.Room) {
		return nil
	}
	return []Message{{Event: EventRoomLine, Data: p.Room}}
}

// walMessages maps a WAL entry event to its one wal-entry message; a payload
// without a well-formed project key maps to nothing.
func walMessages(evt *eventmodel.Event) []Message {
	var p struct {
		Project string `json:"project"`
	}
	if err := json.Unmarshal(evt.Data, &p); err != nil || !taskkey.ValidProject(p.Project) {
		return nil
	}
	return []Message{{Event: EventWALEntry, Data: p.Project}}
}

// parentID reads the parent task id from a whole-task payload ("parentTaskID").
// Of the small payloads only reviews and reports have one. Not hex means "".
func parentID(evt *eventmodel.Event) string {
	var p struct {
		ParentTaskID string `json:"parentTaskID"`
	}
	if err := json.Unmarshal(evt.Data, &p); err != nil || !isHexID(p.ParentTaskID) {
		return ""
	}
	return p.ParentTaskID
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
