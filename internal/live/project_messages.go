package live

import (
	"encoding/json"

	eventmodel "iamhero.dev/internal/event/model"
)

// SpendChangedTopic is published by the waiter's hourly spend roll-up when it
// changed the rows of a project (the payload names it as "projectID"). It moves
// only the chart of that project's page, so it does not cause gtd-changed.
const SpendChangedTopic = "project.spend.changed"

// TiersChangedTopic is published by the waiter when a read of a project's repo
// changed what is known of its tier file (same payload). It moves the tier cards
// of the project page and of its tasks.
const TiersChangedTopic = "project.tiers.changed"

// ReleaseChangedTopic is published when what the release card of a project shows
// changed: a read of its branch, a hold, an approval, the checks (same payload).
const ReleaseChangedTopic = "project.release.changed"

// EventReleaseChanged: the release card of a project changed (Data is the
// project's id). app.js re-fires it as body event "release-changed-<id>".
const EventReleaseChanged = "release-changed"

// OrchestratorChangedTopic is published when the orchestrator settings of a
// project change, a run of it is recorded or it is paused (same payload).
const OrchestratorChangedTopic = "project.orchestrator.changed"

// EventOrchestratorChanged: the orchestrator card of a project changed (Data is
// the project's id). app.js re-fires it as "orchestrator-changed-<id>".
const EventOrchestratorChanged = "orchestrator-changed"

// RoutesChangedTopic is published when a repo or a folder of a project is
// proposed, added, confirmed or removed (same payload).
const RoutesChangedTopic = "project.routes.changed"

// EventRoutesChanged: the Repos & routing panel of a project changed (Data is
// the project's id). app.js re-fires it as "routes-changed-<id>".
const EventRoutesChanged = "routes-changed"

// ScanChangedTopic is published when a security scan of a project ended or its setting
// changed (same payload).
const ScanChangedTopic = "project.scan.changed"

// EventScanChanged: the security scan card of a project changed (Data is the project's
// id). app.js re-fires it as "scan-changed-<id>".
const EventScanChanged = "scan-changed"

// EventProjectChanged: the name, status, texts or workflow of a project changed
// (Data is its id), or a project appeared or went away (Data is empty). app.js
// re-fires it as "project-changed-<id>" and, for the list, "projects-changed".
const EventProjectChanged = "project-changed"

// projectEvents names the message of each event about one project.
var projectEvents = map[string]string{
	SpendChangedTopic: EventSpendChanged, TiersChangedTopic: EventTiersChanged, ReleaseChangedTopic: EventReleaseChanged,
	OrchestratorChangedTopic: EventOrchestratorChanged, RoutesChangedTopic: EventRoutesChanged, ScanChangedTopic: EventScanChanged,
}

// aboutProject says whether Data of a message is the id of a project.
func aboutProject(m Message) bool {
	switch m.Event {
	case EventSpendChanged, EventTiersChanged, EventReleaseChanged, EventOrchestratorChanged, EventRoutesChanged, EventScanChanged:
		return true
	case EventProjectChanged:
		return m.Data != ""
	}
	return false
}

// changedProject maps an event with a whole project to its message.
func changedProject(evt *eventmodel.Event) []Message {
	switch evt.EventType {
	case "project.created", "project.deleted":
		return []Message{{Event: EventProjectChanged}}
	case "project.updated", "project.reviewed", "project.workflow.updated":
	default:
		return nil
	}
	var p struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(evt.Data, &p); err != nil || !isHexID(p.ID) {
		return nil
	}
	return []Message{{Event: EventProjectChanged, Data: p.ID}}
}

// projectMessages maps an event about one project to its one message; a payload
// without a project id maps to nothing.
func projectMessages(evt *eventmodel.Event) []Message {
	var p struct {
		ProjectID string `json:"projectID"`
	}
	if err := json.Unmarshal(evt.Data, &p); err != nil || !isHexID(p.ProjectID) {
		return nil
	}
	return []Message{{Event: projectEvents[evt.EventType], Data: p.ProjectID}}
}
