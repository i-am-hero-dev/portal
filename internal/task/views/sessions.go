package views

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

// SessionRow is one session on the Sessions tab. Machine is agent-reported
// text; templ escapes it.
type SessionRow struct {
	TaskID    string
	SessionID string
	// SubKey is the key of the subtask the session worked on; empty for
	// the task itself (HERO-248).
	SubKey    string
	Machine   string
	Started   string // "Nov 26 14:02"
	ISO       string // datetime attribute
	Duration  string // "23m"
	Turns     string // "42 turns" or "12 of 340 turns"
	State     string // active, paused or idle
	Glyph     string // ● ◐ ○
	StateText string // tooltip: "idle · last turn 2h ago"
	// NoTranscript is a session bound to the task that uploaded no transcript:
	// the row says so instead of loading turns.
	NoTranscript bool
	LastAgo      string // "3h ago", "just now": last hook event, shown in the note
}

// BuildSessions turns the domain summaries into rows at now.
func BuildSessions(taskID string, in []model.SessionSummary, now time.Time) []SessionRow {
	out := make([]SessionRow, 0, len(in))
	for i := range in {
		s := &in[i]
		turns := turnsText(s)
		if s.NoTranscript {
			turns = "no transcript"
		}
		out = append(out, SessionRow{
			NoTranscript: s.NoTranscript, LastAgo: agoSuffix(ageText(now.Sub(s.LastAt))),
			TaskID: taskID, SessionID: s.SessionID, Machine: s.Machine,
			Started: s.StartedAt.UTC().Format("Jan 2 15:04"), ISO: s.StartedAt.UTC().Format("2006-01-02T15:04:05Z"),
			Duration: short(s.LastAt.Sub(s.StartedAt)), Turns: turns,
			State: string(s.State), Glyph: stateGlyph(s.State),
			StateText: fmt.Sprintf("%s · last %s %s", s.State, lastWhat(s.NoTranscript), agoSuffix(ageText(now.Sub(s.LastAt)))),
		})
	}
	return out
}

// turnsText is what the row of a session says about its turns: those of the
// task, and of how many when the session worked on something else too.
func turnsText(s *model.SessionSummary) string {
	if s.TotalTurns > s.Turns {
		return fmt.Sprintf("%d of %d turns", s.Turns, s.TotalTurns)
	}
	return plural(s.Turns, "turn")
}

// SubSessions is the sessions of one subtask, marked with its key.
func SubSessions(subID, subKey string, in []model.SessionSummary, now time.Time) []SessionRow {
	rows := BuildSessions(subID, in, now)
	for i := range rows {
		rows[i].SubKey = subKey
	}
	return rows
}

// sessDomID is the element id of a session row. The task id is part of it
// because one session can appear for the task and for a subtask.
func sessDomID(taskID, sessionID string) string { return "sess-" + taskID + "-" + sessionID }

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

func stateGlyph(s model.LivenessState) string {
	switch s {
	case model.LivenessActive:
		return "●"
	case model.LivenessPaused:
		return "◐"
	}
	return "○"
}

// sessionTurnsURL is the lazy-load URL of one session's turns. The session
// id is checked by the handler (SessionIDRe) before it gets here; PathEscape
// keeps the URL valid for any other caller.
func sessionTurnsURL(taskID, sessionID string) string {
	return "/tasks/" + taskID + "/sessions/" + url.PathEscape(sessionID) + "/turns"
}

// TurnRow is one turn of a transcript. Everything but HTML is plain text
// (agent- or person-written, escaped by templ). HTML is set only for
// prompts and answers and only from pkg/markdown.RenderToHTML.
type TurnRow struct {
	Clock     string // "14:19:05" (UTC)
	ISO       string
	Role      string // user, assistant or tool
	HTML      string // sanitized markdown; empty when rendering failed
	Text      string // fallback shown escaped when HTML is empty
	Tool      string // short tool name ("Bash", "claim_task")
	Summary   string // one line from model.Summarize
	Input     string // the tool call parameters (redacted JSON)
	Sidechain bool
	Error     bool
}

// TurnsView is one fragment of a transcript: an optional toolbar (first
// page only), the rows and the "more" link.
type TurnsView struct {
	TaskID    string
	SessionID string
	First     bool // offset 0: show the toolbar
	Whole     bool // the whole session, not only this task's share
	Total     int
	RowTurns  string // the newest turnsText for the row above; empty for the whole session
	Rows      []TurnRow
	NextURL   string // the turns after these; on the last page it asks for new ones
	MoreLabel string // what the button with NextURL says
	// Where the answer goes: in place of the button, or of everything while
	// there is no turn yet.
	MoreTarget, MoreSwap string
	// MoreID is the id of this page's "Load more" button, LoadedBy that of the
	// button that asked for this page.
	MoreID, LoadedBy string
	// ToggleURL switches between this task's share and the whole session.
	ToggleURL   string
	ToggleLabel string
}

// BuildTurns prepares a page of turns. render converts markdown to
// sanitized HTML and returns "" when it fails.
func BuildTurns(taskID string, page *model.TurnsPage, whole bool, render func(string) string) TurnsView {
	base := sessionTurnsURL(taskID, page.Session.SessionID)
	v := TurnsView{
		TaskID: taskID, SessionID: page.Session.SessionID, First: page.Offset == 0,
		Whole: whole, Total: page.Total,
	}
	if !whole {
		v.RowTurns = turnsText(&page.Session)
	}
	button := "more-" + sessDomID(taskID, page.Session.SessionID) + "-"
	v.LoadedBy = button + strconv.Itoa(page.Offset)
	for i := range page.Turns {
		v.Rows = append(v.Rows, turnRow(&page.Turns[i], page.Session.Cwd, render))
	}
	q := url.Values{}
	if whole {
		q.Set("whole", "1")
	}
	// The agent may still be working: the last page offers the turns that came
	// since. An open transcript is not read again by itself.
	next := page.Next
	if next == 0 {
		next = page.Offset + len(page.Turns)
	}
	q.Set("offset", strconv.Itoa(next))
	v.NextURL, v.MoreID = base+"?"+q.Encode(), button+strconv.Itoa(next)
	v.MoreTarget, v.MoreSwap = "this", "outerHTML"
	if next == 0 {
		v.MoreTarget, v.MoreSwap = "#body-"+sessDomID(taskID, page.Session.SessionID), "innerHTML"
	}
	switch {
	case page.Next > 0:
		v.MoreLabel = "Load more"
	case len(page.Turns) > 0:
		v.MoreLabel = "Load new turns"
	default:
		v.MoreLabel = "No new turns yet · check again"
	}
	if whole {
		v.ToggleURL, v.ToggleLabel = base, "show this task only"
	} else {
		v.ToggleURL, v.ToggleLabel = base+"?whole=1", "show whole session"
	}
	return v
}

func turnRow(t *model.Turn, cwd string, render func(string) string) TurnRow {
	r := TurnRow{
		Clock: t.At.UTC().Format("15:04:05"), ISO: t.At.UTC().Format("2006-01-02T15:04:05Z"),
		Role: t.Role, Sidechain: t.Sidechain, Error: t.Error,
	}
	if t.Role == model.RoleTool {
		r.Tool, r.Input = model.ShortTool(t.Tool), t.Input
		r.Summary = toolLine(t, cwd)
		return r
	}
	r.Text = t.Text
	r.HTML = render(t.Text)
	return r
}

// toolLine reuses the summarizer of the event feed, so a Bash call reads the
// same ("go test ./...") in both places. The stored input is JSON; when it
// does not parse (cut at the cap) the line is just the tool name.
func toolLine(t *model.Turn, cwd string) string {
	var in map[string]any
	if json.Unmarshal([]byte(t.Input), &in) != nil {
		return ""
	}
	a := model.Summarize(&model.Event{
		HookEvent: model.HookPostToolUse, ToolName: t.Tool, Cwd: cwd,
		Payload: bson.M{"tool_input": in},
	})
	return strings.TrimSpace(a.Summary)
}

// lastWhat names what "last" counts in the state tooltip: turns of a
// transcript, or hook events when there is no transcript.
func lastWhat(noTranscript bool) string {
	if noTranscript {
		return "event"
	}
	return "turn"
}
