// Package web — panel_summary.go: helpers for the compact schedule view.
package web

import (
	"strconv"
	"time"

	"iamhero.dev/internal/gtd"
	remindermodel "iamhero.dev/internal/reminder/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// dueState says whether a due date is overdue or due today (UTC days).
func dueState(due *time.Time) (overdue, today bool) {
	if due == nil {
		return false, false
	}
	now := utc.Now()
	if gtd.IsOverdue(due, now) {
		return true, false
	}
	return false, due.UTC().Format("2006-01-02") == now.Format("2006-01-02")
}

// repeatText is "every 2 weeks from completion" or "".
func repeatText(r *taskmodel.RepeatRule) string {
	if r == nil || r.Every <= 0 {
		return ""
	}
	unit := r.Unit
	if r.Every != 1 {
		unit += "s"
	}
	from := "from due date"
	if r.From == "completion" {
		from = "from completion"
	}
	return "every " + strconv.Itoa(r.Every) + " " + unit + " · " + from
}

// summaryReminders leaves out messages to sessions: the Scheduled messages card
// of the same sheet shows them, with their time and outcome.
func summaryReminders(list []*remindermodel.Reminder) []*remindermodel.Reminder {
	var out []*remindermodel.Reminder
	for _, r := range list {
		if r.Channel != remindermodel.ChannelSession {
			out = append(out, r)
		}
	}
	return out
}

// reminderStatusClass colours a reminder's last run.
func reminderStatusClass(s string) string {
	switch {
	case s == "sent":
		return "t-s-green"
	case s == "":
		return ""
	case len(s) >= 7 && s[:7] == "skipped":
		return "t-c-gray"
	}
	return "t-s-red"
}
