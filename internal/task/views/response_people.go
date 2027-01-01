package views

import (
	"time"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// FromModelWithHistory is FromModel for the History tab, as reader sees it.
func FromModelWithHistory(t *model.Task, reader Reader) TaskItem {
	item := FromModel(t)
	item.StatusHistory = fromStatusHistory(t.StatusHistory, reader)
	return item
}

// fromStatusHistory converts model StatusChange entries to template-friendly items
// with calculated durations between consecutive entries.
func fromStatusHistory(history []model.StatusChange, reader Reader) []StatusHistoryItem {
	if len(history) == 0 {
		return nil
	}
	items := make([]StatusHistoryItem, len(history))
	now := utc.Now()

	for i := range history {
		h := &history[i]
		var duration time.Duration
		if i < len(history)-1 {
			duration = history[i+1].ChangedAt.Sub(h.ChangedAt)
		} else {
			duration = now.Sub(h.ChangedAt)
		}
		items[i] = StatusHistoryItem{
			From: h.From, To: h.To,
			ChangedBy: reader.label(statusPerson(h), h.By()), ChangedAt: h.ChangedAt,
			Reason: h.Reason, Auto: h.Auto, Duration: FormatDuration(duration),
		}
	}
	// Reverse so newest entries appear first (AC #2).
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
	return items
}

// claimHolder names the holder of a still active claim, "" otherwise, with
// the same naming as every timeline.
func claimHolder(t *model.Task, now time.Time, reader Reader) string {
	if !t.Claim.ActiveAt(now) {
		return ""
	}
	return reader.label(claimPerson(t.Claim), t.Claim.HolderName())
}

// claimChip is the short name of an agent, and the whole name of a person: cut at a " · "
// it could read as somebody else's, or as "you".
func (t *TaskItem) claimChip() string {
	if t.ClaimIsAgent {
		return ClaimShort(t.ClaimedBy)
	}
	return t.ClaimedBy
}
