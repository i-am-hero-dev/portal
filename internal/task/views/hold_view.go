package views

import (
	"slices"
	"strings"

	"iamhero.dev/internal/task/model"
)

// HoldBeside is what holds a task besides what the review mark names already:
// open tasks and questions. All reasons when there is no such mark.
func HoldBeside(w *model.ReviewWait, reasons []model.HeldReason) []model.HeldReason {
	if w == nil {
		return reasons
	}
	var out []model.HeldReason
	for i := range reasons {
		if k := reasons[i].Kind; k != model.HeldQuestion && (k != model.HeldTask || !slices.Contains(w.Tasks, reasons[i].Ref)) {
			out = append(out, reasons[i])
		}
	}
	return out
}

func holdWords(reasons []model.HeldReason) string {
	words := make([]string, 0, len(reasons))
	for i := range reasons {
		words = append(words, reasons[i].Words())
	}
	return strings.Join(words, " and ")
}

// appendHolds adds when the task went on hold and for what, and how that ended.
func appendHolds(ev []ActivityEvent, t *model.Task, reader Reader) []ActivityEvent {
	for _, h := range t.HeldLog {
		text := "put on hold: " + h.Text
		switch {
		case h.Lifted:
			text = "lifted the hold: " + h.Text
		case h.Ended:
			text = "the hold ended: nothing to wait for any more"
		}
		ev = append(ev, ActivityEvent{At: h.At, Source: reader.label(h.ByID, h.By), Text: text, Tip: text, Agent: h.By != "you" && h.By != "system"})
	}
	return ev
}
