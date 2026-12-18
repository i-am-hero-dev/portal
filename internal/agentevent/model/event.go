// Package model holds the documents of the agentevent domain: raw Claude
// Code hook events and the per-session binding to an iamhero task.
package model

import (
	"strings"
	"time"
	"unicode"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/areascope"
)

// RawRetention is how long an event that is not linked to a task is kept.
// Events of a session bound to a task have no expireAt and live forever.
const RawRetention = 30 * 24 * time.Hour

// Event is one hook call received from a Claude Code session.
type Event struct {
	ID       bson.ObjectID `bson:"_id,omitempty"`
	TenantID string        `bson:"tenantID"`
	// ActorID is the API token that sent the event.
	ActorID        string `bson:"actorID,omitempty"`
	SessionID      string `bson:"sessionID"`
	HookEvent      string `bson:"hookEvent"` // hook_event_name, e.g. PostToolUse
	ToolName       string `bson:"toolName,omitempty"`
	Cwd            string `bson:"cwd,omitempty"`
	TranscriptPath string `bson:"transcriptPath,omitempty"`
	Machine        string `bson:"machine,omitempty"`
	// TaskID/TaskKey are set when the session was bound to a task at the
	// time of the event.
	TaskID  *bson.ObjectID `bson:"taskID,omitempty"`
	TaskKey string         `bson:"taskKey,omitempty"`
	// ProjectID/ProjectKey are set when a routing rule assigned the event
	// to a project (global hook mode). Such an event still expires unless
	// it is also linked to a task.
	ProjectID  *bson.ObjectID `bson:"projectID,omitempty"`
	ProjectKey string         `bson:"projectKey,omitempty"`
	// Scoped is true when the sending token is limited to areas; ScopeAreas
	// are those areas. A routing rule may assign the event only to a
	// project inside them (a Work-laptop token never feeds a Home project),
	// including later, in a back-fill that runs without the token.
	Scoped     bool     `bson:"scoped,omitempty"`
	ScopeAreas []string `bson:"scopeAreas,omitempty"`
	// ReceivedAt is server time (utc.Now), not the time of the hook.
	ReceivedAt time.Time `bson:"receivedAt"`
	// ExpireAt drives the TTL index. Nil for events linked to a task: a
	// document without the field is never removed by the TTL monitor.
	ExpireAt *time.Time `bson:"expireAt,omitempty"`
	// Payload is the whole hook JSON body, stored as received.
	Payload bson.M `bson:"payload"`
}

// Session is the state of one Claude Code session and its task binding.
type Session struct {
	ID          bson.ObjectID  `bson:"_id,omitempty"`
	TenantID    string         `bson:"tenantID"`
	SessionID   string         `bson:"sessionID"`
	TaskID      *bson.ObjectID `bson:"taskID,omitempty"`
	TaskKey     string         `bson:"taskKey,omitempty"`
	Machine     string         `bson:"machine,omitempty"`
	Cwd         string         `bson:"cwd,omitempty"`
	GitRemote   string         `bson:"gitRemote,omitempty"`
	GitBranch   string         `bson:"gitBranch,omitempty"`
	LastEventAt time.Time      `bson:"lastEventAt"`
	LastTool    string         `bson:"lastTool,omitempty"`
	EndedAt     *time.Time     `bson:"endedAt,omitempty"`
	// Closed is set by SessionEnd: the session is over, not just waiting
	// for the next prompt (a Stop only sets EndedAt).
	Closed bool `bson:"closed,omitempty"`
	// ChannelSeenAt is when the session's channel process last asked for
	// messages. A recent value means messages are pushed into the session
	// (it wakes even when idle); otherwise they wait for the hook to pull.
	ChannelSeenAt *time.Time `bson:"channelSeenAt,omitempty"`
	CreatedAt     time.Time  `bson:"createdAt"`
	// Name is the name Claude Code gave the session, sent by the hook; it
	// changes as the session's topic changes.
	Name string `bson:"name,omitempty"`
	// Title is the owner's own name for the session (Sessions page); it
	// wins over Name until the owner clears it.
	Title string `bson:"title,omitempty"`
	// PluginVersion is the iamhero plugin build the session's hook last
	// reported, so the owner sees which machine still runs an old plugin.
	PluginVersion string `bson:"pluginVersion,omitempty"`
}

// CleanSessionName folds whitespace and drops control and bidi-format
// characters, so an agent-written name cannot reorder the text around it
// on the page (escaping alone does not stop that).
func CleanSessionName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// MaxSessionTitle caps a session name or title (characters).
const MaxSessionTitle = 200

// DisplayName is what the pages show for the session: the owner's title,
// else Claude Code's name, else "" (the page then shows the short id).
func (s *Session) DisplayName() string {
	if s.Title != "" {
		return s.Title
	}
	return s.Name
}

// ChannelLiveWindow is how long after its last poll a channel still counts
// as live. The channel polls every few seconds, so a few missed polls are
// tolerated before the session falls back to "pull".
const ChannelLiveWindow = 30 * time.Second

// HasLiveChannel reports whether the session's channel polled within
// ChannelLiveWindow of now.
func (s *Session) HasLiveChannel(now time.Time) bool {
	return s != nil && s.ChannelSeenAt != nil && now.Sub(*s.ChannelSeenAt) < ChannelLiveWindow
}

// Bound reports whether the session currently works on a task.
func (s *Session) Bound() bool { return s != nil && s.TaskID != nil }

// SessionUpdate is what one event changes in its session. It is applied as
// one upsert, so the session document exists after the first event even
// when it is not bound to any task.
type SessionUpdate struct {
	SessionID string
	Machine   string
	Cwd       string
	GitRemote string
	GitBranch string
	// Name is Claude Code's session name; empty keeps the previous value.
	Name     string
	LastTool string // empty keeps the previous value
	// PluginVersion is the hook's plugin build; empty keeps the previous.
	PluginVersion string
	At            time.Time
	// Bind sets the binding; Unbind removes it. Both false keeps it.
	Bind    *Binding
	Unbind  bool
	EndedAt *time.Time // set by Stop/SessionEnd
	// Closed marks a SessionEnd (with EndedAt); Stop leaves it false.
	Closed bool
	// Reopen clears endedAt: any other event after a Stop revives the session.
	Reopen bool
}

// Binding is the task a session works on.
type Binding struct {
	TaskID  bson.ObjectID
	TaskKey string
}

// AllowsArea reports whether the token that sent the event may see area.
// Events of unlimited tokens (the owner's) allow every area.
func (e *Event) AllowsArea(area string) bool {
	return !e.Scoped || areascope.Contains(e.ScopeAreas, area)
}
