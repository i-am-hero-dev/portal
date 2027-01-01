package views

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
)

// SessionTakeOverData is the take over of the session page: what the runs
// line of the task page offers for the same run.
type SessionTakeOverData struct {
	TaskID, TaskKey, RunID, Machine string
	// Button is the label of the button and Confirm its question; "" = none.
	Button, Confirm string
	// Refused stands in place of the button.
	Refused *model.Refusal
	// Status says what became of a take over that was asked for.
	Status string
	// OnTask is the control for it that only the task page has; "" = none.
	OnTask string
	// Error is why the last press changed nothing.
	Error string
}

// TakeOverOf decides what the page offers person.
func TakeOverOf(s *service.SessionSnapshot, person string, runs *RunsData) SessionTakeOverData {
	r := s.Run
	d := SessionTakeOverData{TaskID: r.TaskID.Hex(), TaskKey: r.TaskKey, RunID: r.ID.Hex(), Machine: r.RunnerName}
	if s.TakeOver == nil {
		return d
	}
	runs.Runs = s.TakeOver.Runs
	no := model.HandOffRefusal(r, person, s.TakeOver.Machines, runs.Now)
	if model.IsLive(r.State) {
		switch {
		case r.TakeOverAfter:
			d.Status = "take over asked: " + takeOverWaits(r)
			if !r.CancelRequested {
				d.OnTask = "Stop"
			}
		case no != nil && liveTakeOverShown(r):
			d.Refused = no
		case liveTakeOverable(r):
			d.Button, d.Confirm = liveTakeOverLabel(r), liveTakeOverConfirm(r)
		}
		return d
	}
	d.Status, d.OnTask = openedByHand(r, runs.Runs)
	if d.Status == "" && strings.HasPrefix(r.Reason, model.NotTakenOver) {
		d.Status = r.Reason // asked for, but it did not come
	}
	if t := runs.TakeOverable(); t == nil || t.ID != r.ID || !s.TakeOver.ForAgent || s.TakeOver.Check {
		return d
	}
	if no != nil {
		d.Refused = no
		if d.Status == r.Reason {
			d.Status = "" // one reason is enough, and this one is newer
		}
		return d
	}
	d.Button, d.Confirm = "Take over in herdr", endedTakeOverConfirm(r)
	return d
}

// openedByHand says what became of the newest hands-on run that opens the
// session of r, and which control for it is on the task page; "" when there
// is none.
func openedByHand(r *model.Run, runs []*model.Run) (status, onTask string) {
	for _, o := range runs {
		if !o.OpensHandOff() || o.ResumeSession != r.SessionID {
			continue
		}
		switch {
		case o.State == model.RunQueued:
			return "taken over: opens in herdr on " + r.RunnerName + " when the runner there picks it up", ""
		case model.IsLive(o.State):
			return "taken over: open in herdr on " + r.RunnerName, ""
		case o.SessionID != "":
			return "taken over in herdr on " + r.RunnerName + ".", "Resume"
		case o.Reason != "":
			return "the session did not open: " + o.Reason, ""
		}
		return "the session did not open in herdr on " + r.RunnerName, ""
	}
	return "", ""
}

func (d *SessionTakeOverData) shown() bool {
	return d.Button != "" || d.Refused != nil || d.Status != "" || d.Error != ""
}

// Version changes with what the block shows, so a refresh leaves an unchanged
// one, and the keyboard focus in it, alone.
func (d *SessionTakeOverData) Version() string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%q %q %q %q %q", d.Button, d.Confirm, d.Status, d.OnTask, d.refusal()))
	return fmt.Sprintf("%x", sum[:6])
}

func (d *SessionTakeOverData) refusal() string {
	if d.Refused == nil {
		return ""
	}
	return d.Refused.Why + d.Refused.Choice
}

// said is the block in words, for a screen reader.
func (d *SessionTakeOverData) said() string {
	switch {
	case d.Refused != nil:
		return "Can't take over: " + d.Refused.Why
	case d.Status != "":
		return d.Status
	case d.Button != "":
		return d.Button + " is available"
	}
	return ""
}
