// Package views renders the "Scheduled messages" card of the task page:
// messages iamhero writes into a Claude Code session at a set time.
package views

import (
	"fmt"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	eventmodel "iamhero.dev/internal/agentevent/model"
	remindermodel "iamhero.dev/internal/reminder/model"
)

// maxShownText cuts the message in the list; the whole text is in the title.
const maxShownText = 140

// Card is the data of the card.
type Card struct {
	// TaskID is the parsed hex id of the task (safe in URLs and event names).
	TaskID   string
	Items    []Item
	Sessions []SessionOption
	// Off is set when the scheduler (Temporal) is not connected.
	Off bool
}

// Item is one scheduled message.
type Item struct {
	ID string
	// When is "2026-12-16 02:00 UTC" or "cron 0 2 * * * (UTC)".
	When string
	// WhenISO is the machine-readable time of a one-time message ("" for cron).
	WhenISO string
	// Target is the session's name as stored when the message was scheduled.
	Target string
	Text   string
	// Status is the last run's outcome, or "pending" before the first run.
	Status string
	// Active is false once a one-time message ran.
	Active bool
}

// SessionOption is a session that can take a message right now.
type SessionOption struct {
	ID    string
	Label string
}

// NewItem converts a stored reminder into a row. Everything here is text an
// agent may have written (session name, message): the templ escapes it.
func NewItem(r *remindermodel.Reminder) Item {
	it := Item{ID: r.ID.Hex(), Target: r.SessionName, Text: r.Message, Status: r.LastStatus, Active: r.Enabled}
	if it.Target == "" {
		it.Target = r.SessionID
	}
	if r.At != nil {
		it.When = r.At.UTC().Format("2006-01-02 15:04") + " UTC"
		it.WhenISO = r.At.UTC().Format(time.RFC3339)
	} else {
		it.When = "cron " + r.Cron + " (UTC)"
	}
	if it.Status == "" {
		it.Status = "pending"
	}
	return it
}

func (c Card) url() string { return "/tasks/" + c.TaskID + "/scheduled-messages" }

func (c Card) triggers() string {
	return "fresh-refresh, gtd-changed from:body, task-changed-" + c.TaskID + " from:body, agent-activity-" + c.TaskID + " from:body, poll-offline-5m from:body"
}

// skip holds a push while the owner fills the form.
const skip = "gtd-changed task-changed agent-activity|busy|#sched-msgs"

func (c Card) count() string {
	if len(c.Items) == 0 {
		return ""
	}
	return fmt.Sprintf("%d", len(c.Items))
}

func (it Item) shownText() string {
	if utf8.RuneCountInString(it.Text) <= maxShownText {
		return it.Text
	}
	return string([]rune(it.Text)[:maxShownText]) + "…"
}

// statusClass colours the outcome: sent green, skipped grey, failed red,
// not run yet outlined.
func (it Item) statusClass() string {
	switch {
	case strings.HasPrefix(it.Status, remindermodel.StatusSent):
		return "t-s-green"
	case it.Status == "pending":
		return "t-s-out"
	case len(it.Status) >= 7 && it.Status[:7] == "skipped":
		return "t-c-gray"
	}
	return "t-s-red"
}

// maxLabelName cuts a long session name in the select: a name of hundreds of
// characters would make the select, and the sheet around it, scroll sideways.
const maxLabelName = 60

// SessionLabel names a session in the select: its name (else the short id),
// cut to maxLabelName, then the machine and the last folder segment, so two
// sessions with one name can still be told apart.
func SessionLabel(s *eventmodel.Session) string {
	label := s.DisplayName()
	if utf8.RuneCountInString(label) > maxLabelName {
		label = string([]rune(label)[:maxLabelName-1]) + "…"
	}
	if label == "" {
		label = s.SessionID
		if len(label) > 8 {
			label = label[:8]
		}
	}
	if s.Machine != "" {
		label += " · " + s.Machine
	}
	if s.Cwd != "" {
		label += " · " + path.Base(s.Cwd)
	}
	return label
}

// UniqueLabels appends the first 4 characters of the id to labels that
// several options share, so identical-looking sessions can be told apart.
func UniqueLabels(opts []SessionOption) {
	seen := map[string]int{}
	for _, o := range opts {
		seen[o.Label]++
	}
	for i, o := range opts {
		if seen[o.Label] > 1 {
			id := o.ID
			if len(id) > 4 {
				id = id[:4]
			}
			opts[i].Label += " · " + id
		}
	}
}
