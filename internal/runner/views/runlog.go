package views

import (
	"fmt"
	"time"
	"unicode/utf8"

	"iamhero.dev/internal/runner/model"
)

// RunLogData is the data of the task page's log tail card (HERO-167).
type RunLogData struct {
	TaskID string
	// Run is the task's newest run; nil when the task never ran.
	Run *model.Run
	// Log is that run's output tail; nil when it sent none.
	Log *model.RunLog
	Now time.Time
}

// Text is the tail to show ("" = none yet).
func (d *RunLogData) Text() string {
	if d.Log == nil {
		return ""
	}
	return d.Log.Text
}

// Cut reports that the hub kept only the end of the output.
func (d *RunLogData) Cut() bool {
	return d.Log != nil && d.Log.Total > int64(utf8.RuneCountInString(d.Log.Text))
}

// triggers re-fetch the card when the run stored output (run-log) or changed
// state (run-changed), on the freshness dot, and by a slow poll while the
// live stream is down. TaskID is a parsed hex id, so it is safe in a name.
func (d *RunLogData) triggers() string {
	// run-changed (no id) is what app.js emits after the live stream
	// reconnects: whatever was missed while offline is fetched at once.
	return fmt.Sprintf("run-log-%s from:body throttle:2s, run-changed-%s from:body, run-changed from:body, fresh-refresh, poll-offline-30s from:body", d.TaskID, d.TaskID)
}

// hostedOutput: what the run wrote is on its session page, not in this log.
func (d *RunLogData) hostedOutput() bool {
	r := d.Run
	return r != nil && !r.Others && d.Text() == "" && (r.SessionHigh > 0 || r.KeeperSession && model.IsLive(r.State))
}

// emptyLine is the one line shown while there is no output.
func (d *RunLogData) emptyLine() string {
	if d.Run != nil && d.Run.Others {
		return "owner only"
	}
	if d.hostedOutput() {
		return "see its session"
	}
	if d.Run != nil && model.IsLive(d.Run.State) {
		return "no output yet"
	}
	return "this run sent no output"
}
