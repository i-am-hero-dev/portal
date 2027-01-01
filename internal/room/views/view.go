// Package views renders the room panel of the task and project pages: the
// IRC-like log of a room, who listens to it, and the owner's post field.
// Everything that comes from a line (author, machine, text) is written by
// agents and is untrusted: it only reaches the page through templ escaping.
package views

import (
	"fmt"
	"slices"
	"strconv"
	"unicode/utf8"

	"iamhero.dev/internal/room/model"
)

// maxMembersShown keeps the member row to three lines on a phone; the rest
// opens with one press.
const maxMembersShown = 3

// LineView is one row of the log, ready to draw.
type LineView struct {
	ID string
	// Clock is HH:MM (UTC); Full is the timestamp for the tooltip; ISO is
	// the machine-readable value of the <time> element.
	Clock, Full, ISO string
	// Day is set on the first line of a calendar day (UTC) and draws a date
	// separator above it, because HH:MM alone does not say which day.
	Day string
	// Who is "you" for the owner's lines, else "name · machine".
	Who  string
	Text string
	// Own marks the reader's lines, Person any line a person wrote (not an
	// agent); Request and System the kind of the line.
	Own, Person, Request, System bool
}

// MemberView is one listening session.
type MemberView struct {
	// Label is "name · machine".
	Label string
	// Why is the tooltip: held task, worked in repo, joined.
	Why string
}

// PanelData is everything the room panel shows.
type PanelData struct {
	// Name is the room without "#": the project key or the task key.
	Name string
	// Base is the URL prefix of the panel's routes, e.g. /tasks/<id>/room.
	Base    string
	Lines   []LineView
	Members []MemberView
	// More are the members that did not fit the member row.
	More []MemberView
	// MembersUnknown is set when the member list could not be read; the row
	// then says so instead of "no session is listening".
	MembersUnknown bool
	// Embed renders the panel inside another card (the task page's tab
	// card) instead of as a card of its own.
	Embed bool
}

// NewPanelData turns stored lines (oldest first) and members into the view.
func NewPanelData(name, base string, lines []model.Line, members []model.Member) PanelData {
	d := PanelData{Name: name, Base: base}
	day := ""
	for i := range lines {
		l := &lines[i]
		at := l.CreatedAt.UTC()
		v := LineView{
			ID: l.ID.Hex(), Clock: at.Format("15:04"), Full: at.Format("2006-01-02 15:04:05") + " UTC",
			ISO: at.Format("2006-01-02T15:04:05Z"), Who: who(l), Text: l.Text,
			Own: l.FromOwner && !l.Others, Person: l.FromOwner, Request: l.Kind == model.KindRequest, System: l.Kind == model.KindSystem,
		}
		if date := at.Format("2006-01-02"); date != day {
			day, v.Day = date, date
		}
		d.Lines = append(d.Lines, v)
	}
	for i := range members {
		m := MemberView{Label: memberLabel(&members[i]), Why: whyText(members[i].Why)}
		if i < maxMembersShown {
			d.Members = append(d.Members, m)
		} else {
			d.More = append(d.More, m)
		}
	}
	return d
}

// who is the author column: the owner is "you"; an agent is its session name
// and machine.
func who(l *model.Line) string {
	if l.FromOwner && !l.Others {
		return "you"
	}
	if l.Machine != "" {
		return l.Author + " · " + l.Machine
	}
	return l.Author
}

// memberLabel is "name · machine"; a session without a name shows its short
// id so the chip is never empty.
func memberLabel(m *model.Member) string {
	name := m.Name
	if name == "" {
		name = "session " + m.Session[:min(8, len(m.Session))]
	}
	if m.Machine != "" {
		return name + " · " + m.Machine
	}
	return name
}

func whyText(ws []model.Why) string {
	out := ""
	for i, w := range ws {
		if i > 0 {
			out += ", "
		}
		out += string(w)
	}
	return out
}

// LogURL is the live part's refresh, and PostURL the owner's post. Embedded
// they carry embed=1, so the refreshed part keeps the tab's look and the
// answer raises room-shown (the task page marks its room tab seen on it).
func (d PanelData) LogURL() string { return d.Base + "/log" + d.embedQuery() }

// PostURL: see LogURL.
func (d PanelData) PostURL() string { return d.Base + "/post" + d.embedQuery() }

func (d PanelData) embedQuery() string {
	if d.Embed {
		return "?embed=1"
	}
	return ""
}

// Triggers wakes the live part on the freshness dot, on the push of this
// room, on the plain "room-line" the page fires once after the stream comes
// back, and on the slow poll while the stream is down.
func (d PanelData) Triggers() string {
	return "fresh-refresh, room-line-" + d.Name + " from:body, room-line from:body, poll-offline-5m from:body"
}

// CountText is the line count in the header.
func (d PanelData) CountText() string { return strconv.Itoa(len(d.Lines)) }

// LinesText is the count with its word: "1 line", "2 lines".
func (d PanelData) LinesText() string {
	if len(d.Lines) == 1 {
		return "1 line"
	}
	return d.CountText() + " lines"
}

// longMember is how many letters of a name fit beside another one on a phone.
const longMember = 20

// folded says whether the member row is a button: there are more members than
// it shows, or a name that is cut to one line.
func (d PanelData) folded() bool {
	return len(d.More) > 0 || slices.ContainsFunc(d.Members, func(m MemberView) bool {
		return utf8.RuneCountInString(m.Label) > longMember
	})
}

// MoreText is the end of the folded member row: what a press shows.
func (d PanelData) MoreText() string {
	if len(d.More) == 0 {
		return "full names"
	}
	return "+" + strconv.Itoa(len(d.More)) + " more"
}

// StatusView is the line under the owner's field that says what happened to
// the last message: stored and sent to everybody, sent to some, or stored
// but not sent. Bad marks the last two; RetryURL is set when a retry can
// still reach somebody.
type StatusView struct {
	Text     string
	Bad      bool
	RetryURL string
}

// NewStatus words a delivery for the owner. base is the panel's URL prefix.
func NewStatus(base string, d *model.Delivery) StatusView {
	retry := base + "/retry/" + d.LineID
	switch {
	case d.MembersUnknown:
		return StatusView{Text: "Last message: saved, but the member list could not be read: no session got it yet.", Bad: true, RetryURL: retry}
	case d.Members == 0:
		return StatusView{Text: "Last message: saved. No session is listening, so nobody got it; agents can still read it with room_read."}
	case d.Failed > 0:
		return StatusView{
			Text: fmt.Sprintf("Last message: saved. Sent to %d of %d sessions; %d could not be reached.", d.Sent, d.Members, d.Failed),
			Bad:  true, RetryURL: retry,
		}
	case d.Members == 1:
		return StatusView{Text: "Last message: saved and sent to the 1 member session."}
	default:
		return StatusView{Text: fmt.Sprintf("Last message: saved and sent to all %d member sessions.", d.Members)}
	}
}
