package views

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// ActivityEvent is one line of the activity log in the task side sheet.
// The log is assembled from data the task already carries (creation,
// status history, references) plus its comments, newest first.
type ActivityEvent struct {
	At     time.Time
	Source string // who or what: comment author, "status", "link", "task"
	Text   string
	// Agent marks comments written by an AI agent (shown in cyan).
	Agent bool
	// Tip, when set, keeps the line to one row (ellipsis) and carries the
	// full text for the tooltip. Used for lines with free-form labels.
	Tip string
}

// SheetData feeds the task side sheet (activity + debug tabs).
type SheetData struct {
	TaskID   string
	Tab      string // "activity", "agent", "sessions", "assistant" or "debug"
	Events   []ActivityEvent
	Debug    []DebugRow
	Raw      string // indented JSON of the stored task, for debugging
	Comments int
	Agent    AgentPane
	// Sessions are the Claude Code sessions that worked on the task and
	// have a transcript; the Sessions tab exists only when there are some.
	Sessions []SessionRow
}

// AgentPane is the Agent tab: the current claim (lease), its heartbeat
// strip and the agents' latest progress/blocker notes.
type AgentPane struct {
	Claimed  bool // a claim exists (maybe expired)
	Active   bool // the lease still holds
	Who      string
	IsAgent  bool
	Since    string // "14:19 · 22m"
	Expires  string // "14:49 · 8m left" or "expired 3m ago"
	LastBeat string
	// Slots: last 2h in 5-minute slots, oldest first; true = a beat landed.
	Slots []bool
	Notes []ActivityEvent // agent progress/blocker comments, newest first
	// beatAt is the newest claim heartbeat; AddActivity merges event
	// times into Slots and LastBeat.
	beatAt time.Time
	// Live, Now, Prompt and Feed come from the hook events (AddActivity).
	Live   *LivenessView
	Now    *FeedRow // the latest event
	Prompt *FeedRow // the latest prompt of the person
	Feed   []FeedRow
}

// DebugRow is one label/value line of the debug tab.
type DebugRow struct{ Label, Value string }

// BuildActivity merges the task's own history with its comments.
func BuildActivity(t *model.Task, comments []*model.Comment) []ActivityEvent {
	ev := make([]ActivityEvent, 0, 1+len(t.StatusHistory)+len(t.ClaimLog)+len(t.TagHistory)+len(t.LinkHistory)+len(t.References)+len(comments))
	ev = append(ev, ActivityEvent{At: t.CreatedAt, Source: "task", Text: "created"})
	ev = appendStatusAndClaims(ev, t)
	for _, tc := range t.TagHistory {
		ev = append(ev, ActivityEvent{At: tc.At, Source: tc.By, Text: tagText(tc), Agent: tc.By != "you" && tc.By != "repeat"})
	}
	for _, lc := range t.LinkHistory {
		ev = append(ev, ActivityEvent{At: lc.At, Source: lc.By, Text: linkText(lc), Agent: lc.By != "you" && lc.By != "repeat", Tip: linkTip(lc)})
	}
	for _, r := range t.References {
		label := r.ExtractedKey
		if label == "" {
			label = r.URL
		}
		ev = append(ev, ActivityEvent{At: r.AddedAt, Source: "link", Text: string(r.SourceType) + " " + label})
	}
	for _, c := range comments {
		who := commentAuthor(c) // same name as the comment list: "you", agent name, "system"
		text := "commented: " + firstLine(c.Body)
		if c.Report != nil {
			text = "report (" + strings.ReplaceAll(c.Report.State, "_", " ") + "): " + c.Report.Summary
		}
		// Tip makes the row one clipped line with the full text on hover.
		ev = append(ev, ActivityEvent{At: c.CreatedAt, Source: who, Text: text, Tip: text, Agent: c.AuthorType == "agent"})
	}
	sort.SliceStable(ev, func(i, j int) bool { return ev[i].At.After(ev[j].At) })
	return ev
}

// BuildDebug lists the identifiers and raw document of a task.
func BuildDebug(t *model.Task, projectKey string, depth, maxDepth int) (rows []DebugRow, raw string) {
	rows = []DebugRow{
		{"id", t.ID.Hex()},
		{"project", t.ProjectID.Hex() + " · " + projectKey},
		{"depth", strconv.Itoa(depth) + " of " + strconv.Itoa(maxDepth)},
		{"created", t.CreatedAt.UTC().Format("2006-01-02 15:04:05")},
		{"updated", t.UpdatedAt.UTC().Format("2006-01-02 15:04:05")},
	}
	if t.ParentTaskID != nil {
		rows = append(rows, DebugRow{"parent", t.ParentTaskID.Hex()})
	}
	b, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return rows, "cannot encode: " + err.Error()
	}
	return rows, string(b)
}

// firstLine is the first line of s. It is not cut: the view clips it with
// CSS (one line, ellipsis) and shows the whole line on hover.
func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// heartbeatSlots and slotWidth: 24 slots of 5 minutes = the last 2 hours.
const (
	heartbeatSlots = 24
	slotWidth      = 5 * time.Minute
)

// BuildAgent describes the claim on t at now plus agent notes.
func BuildAgent(t *model.Task, comments []*model.Comment, now time.Time) AgentPane {
	var p AgentPane
	for i := len(comments) - 1; i >= 0 && len(p.Notes) < 5; i-- {
		c := comments[i]
		if c.AuthorType == "agent" && (c.Type == model.CommentProgress || c.Type == model.CommentBlocker) {
			p.Notes = append(p.Notes, ActivityEvent{At: c.CreatedAt, Source: c.Type, Text: firstLine(c.Body), Agent: true})
		}
	}
	c := t.Claim
	if c == nil {
		return p
	}
	p.Claimed, p.Active = true, c.ActiveAt(now)
	p.Who, p.IsAgent = c.ActorName, c.ActorType == "agent"
	switch {
	case p.Who != "":
	case c.ActorType == "user":
		p.Who = "you" // a person claimed from the API with their session
	default:
		p.Who = c.ActorID
	}
	p.Since = c.ClaimedAt.UTC().Format("15:04") + " · " + short(now.Sub(c.ClaimedAt))
	if p.Active {
		p.Expires = c.ExpiresAt.UTC().Format("15:04") + " · " + short(c.ExpiresAt.Sub(now)) + " left"
	} else {
		p.Expires = "expired " + short(now.Sub(c.ExpiresAt)) + " ago"
	}
	p.Slots = make([]bool, heartbeatSlots)
	start := now.Add(-heartbeatSlots * slotWidth)
	for _, b := range c.Beats {
		if i := int(b.Sub(start) / slotWidth); i >= 0 && i < heartbeatSlots {
			p.Slots[i] = true
		}
	}
	if n := len(c.Beats); n > 0 {
		p.beatAt = c.Beats[n-1]
		p.LastBeat = beatText(p.beatAt, now)
	}
	return p
}

// short renders a duration as "45s", "22m" or "3h10m".
func short(d time.Duration) string {
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m"
	default:
		return strconv.Itoa(int(d.Hours())) + "h" + strconv.Itoa(int(d.Minutes())%60) + "m"
	}
}

// eventTime shows the clock for today's events, date+time this year,
// and the full date for older ones.
func eventTime(e ActivityEvent) string {
	at := e.At.UTC()
	if at.Format("2006-01-02") == utc.Now().Format("2006-01-02") {
		return at.Format("15:04")
	}
	if at.Year() != utc.Now().Year() {
		return at.Format("2006-01-02")
	}
	return at.Format("Jan 02 15:04")
}

func countTrue(b []bool) int {
	n := 0
	for _, v := range b {
		if v {
			n++
		}
	}
	return n
}

// linkText reads "added link Standup" / "removed link github.com". The label
// may be agent-written: it stays plain text here (templ escapes it), first
// line only.
func linkText(c model.LinkChange) string {
	label := firstLine(c.Label)
	if c.Source {
		if c.Removed {
			return "cleared source " + label
		}
		return "set source " + label
	}
	if c.Removed {
		return "removed link " + label
	}
	return "added link " + label
}

// linkTip is the untruncated one-line text for the tooltip of a link event.
func linkTip(c model.LinkChange) string {
	label, _, _ := strings.Cut(strings.TrimSpace(c.Label), "\n")
	verb := "added link "
	switch {
	case c.Source && c.Removed:
		verb = "cleared source "
	case c.Source:
		verb = "set source "
	case c.Removed:
		verb = "removed link "
	}
	return c.By + " " + verb + label
}

// tagText reads like the tag chip: "tagged client:acme", "untagged home".
func tagText(c model.TagChange) string {
	name := c.Key
	if c.Value != "" {
		name += ":" + c.Value
	}
	if c.Removed {
		return "untagged " + name
	}
	return "tagged " + name
}
