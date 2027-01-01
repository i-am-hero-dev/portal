package views

import (
	"fmt"
	"strconv"
)

// taskTabs are the tabs of the task page card, in order. The room is a tab
// next to the comments: both are the conversation about the task.
var taskTabs = []string{"comments", "room", "history", "related"}

// IsTaskTab says whether name is one of the task page tabs.
func IsTaskTab(name string) bool {
	for _, t := range taskTabs {
		if t == name {
			return true
		}
	}
	return false
}

// tabNavURL is the nav with badges for the open tab.
func tabNavURL(taskID, active string) string {
	return fmt.Sprintf("/tasks/%s/tab/nav?active=%s", taskID, active)
}

// tabNavFirstURL is the nav the tab section fetches right after it is
// shown, and the nav's own refresh on a push. For the room tab neither marks
// the room seen: the room log loads by requests of its own and may fail;
// only a log answer that reached the page marks it (roomShownTrigger,
// tabNavURL).
func tabNavFirstURL(taskID, active string) string {
	if active == "room" {
		return tabNavURL(taskID, active) + "&mark=0"
	}
	return tabNavURL(taskID, active)
}

// roomShownTrigger is the event the room panel's answer raises (HX-Trigger)
// once the log of the task's room is rendered; on it the room tab is marked
// seen.
func roomShownTrigger(key string) string { return "room-shown-" + key + " from:body" }

// tabNavTriggers refreshes the badges on a new comment (the comments push of
// this task), a new line in the task's room, and the recovery push after the
// stream comes back.
func tabNavTriggers(taskID, key, activeTab string) string {
	room := "room-line-" + key + " from:body, room-line from:body"
	if activeTab == "comments" {
		// The comments swap already reloads the nav with updated badges.
		return room
	}
	return "task-panel-comments-" + taskID + " from:body, task-panel from:body, " + room
}

// badgeText caps a badge at 99+.
func badgeText(n int) string {
	if n > 99 {
		return "99+"
	}
	return strconv.Itoa(n)
}

// badgeTitle says what the badge counts.
func badgeTitle(tab string, n int) string {
	what := "comment"
	if tab == "room" {
		what = "room line"
	}
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%s new %s since you last opened this tab", badgeText(n), what)
}
