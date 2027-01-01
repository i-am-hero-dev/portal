// Package model holds the documents of the agentevent domain: raw Claude
// Code hook events and the per-session binding to an iamhero task.
package model

import (
	"time"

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
	// OwnerID is the person whose session it is; "" (stored before shared
	// tenants) = the person whose tenant it is.
	OwnerID string `bson:"ownerID,omitempty"`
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
	// Failed: the tool said that the call failed.
	Failed bool `bson:"failed,omitempty"`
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
	ID       bson.ObjectID `bson:"_id,omitempty"`
	TenantID string        `bson:"tenantID"`
	// OwnerID is the person whose session it is; "" (stored before shared
	// tenants) = the person whose tenant it is. See SeenBy.
	OwnerID   string         `bson:"ownerID,omitempty"`
	SessionID string         `bson:"sessionID"`
	TaskID    *bson.ObjectID `bson:"taskID,omitempty"`
	TaskKey   string         `bson:"taskKey,omitempty"`
	// BindID is the claim that bound it to the task, see Binding.ID. Nil in older rows.
	BindID    *bson.ObjectID `bson:"bindID,omitempty"`
	Machine   string         `bson:"machine,omitempty"`
	Cwd       string         `bson:"cwd,omitempty"`
	GitRemote string         `bson:"gitRemote,omitempty"`
	// StartDir and RepoRoot: see Place.
	StartDir    string    `bson:"startDir,omitempty"`
	RepoRoot    string    `bson:"repoRoot,omitempty"`
	GitBranch   string    `bson:"gitBranch,omitempty"`
	LastEventAt time.Time `bson:"lastEventAt"`
	LastTool    string    `bson:"lastTool,omitempty"`
	// LastHook is the hook event of the newest event (PostToolUse, Stop,
	// Notification ...). With LastTool it tells "the agent asked the owner
	// and waits" from "the agent went silent".
	LastHook string     `bson:"lastHook,omitempty"`
	EndedAt  *time.Time `bson:"endedAt,omitempty"`
	// RestsSince: see RestingSince.
	RestsSince *time.Time `bson:"restsSince,omitempty"`
	// Closed is set by SessionEnd: the session is over, not just waiting
	// for the next prompt (a Stop only sets EndedAt).
	Closed bool `bson:"closed,omitempty"`
	// Begun is set by the first sign of work and stays: a prompt, a tool, anything
	// but the start of the session. See Untouched.
	Begun bool `bson:"begun,omitempty"`
	// OpenedAt is the first mark of a new session. OpenPending is the project whose pickup is not
	// done, OpenTriedAt its last try. See Storage.MarkOpened.
	OpenedAt    *time.Time     `bson:"openedAt,omitempty"`
	OpenPending *bson.ObjectID `bson:"openPending,omitempty"`
	OpenTriedAt *time.Time     `bson:"openTriedAt,omitempty"`
	// ChannelSeenAt is when the session's channel process last asked for
	// messages. A recent value means messages are pushed into the session
	// (it wakes even when idle); otherwise they wait for the hook to pull.
	ChannelSeenAt *time.Time `bson:"channelSeenAt,omitempty"`
	CreatedAt     time.Time  `bson:"createdAt"`
	// DeliveryProblem is why the runner cannot bring messages to a session
	// that is open, in its words; "" when it can. The newest event decides.
	DeliveryProblem string `bson:"deliveryProblem,omitempty"`
	// Name is the name Claude Code gave the session, sent by the hook; it
	// changes as the session's topic changes.
	Name string `bson:"name,omitempty"`
	// Title is the owner's own name for the session (Sessions page); it
	// wins over Name until the owner clears it.
	Title string `bson:"title,omitempty"`
	// PluginVersion is the iamhero plugin build the session's hook last
	// reported, so the owner sees which machine still runs an old plugin.
	PluginVersion string `bson:"pluginVersion,omitempty"`
	// MCPCallers are the actor ids of this session's MCP calls, "<token
	// id>#<X-Iamhero-Session>": one per claude process that ran it. The hook
	// reports the name, the hub adds the token it came with. Empty for other
	// agents and older plugins. See MadeBy.
	MCPCallers []string `bson:"mcpCallers,omitempty"`
	// TokenID is the token whose hook reported the session first. Only events
	// with this token add to MCPCallers, so the holder of another token cannot
	// make the session their own.
	TokenID string `bson:"tokenID,omitempty"`
	// Process is where the session runs; nil for other agents and older hooks.
	Process *Process `bson:"process,omitempty"`
	// Tokens is what it used, summed with every stored transcript; nil = not known.
	Tokens *SessionTokens `bson:"tokens,omitempty"`
	// Hidden is set by ForOthers, never stored: the reader does not own the
	// session, so what is missing here is withheld, not unknown.
	Hidden bool `bson:"-"`
}

// SeenBy reports whether the session is that person's. The others of a shared
// tenant may know that an agent works on a shared task, not whose machine it
// is on, what it is called or what it does.
func (s *Session) SeenBy(person string) bool {
	if s.OwnerID == "" {
		return s.TenantID == person
	}
	return s.OwnerID == person
}

// ForOthers is what a member who does not own the session reads of it: that it
// exists, on which task, and when it was last active.
func (s *Session) ForOthers() Session {
	return Session{
		Hidden: true, TenantID: s.TenantID, OwnerID: s.OwnerID, TaskID: s.TaskID, TaskKey: s.TaskKey,
		LastEventAt: s.LastEventAt, EndedAt: s.EndedAt, Closed: s.Closed, CreatedAt: s.CreatedAt,
	}
}

// ChannelLiveWindow is how long after its last poll a channel still counts as
// live. The runner polls every few seconds, but on a busy computer it can be
// silent for minutes while its sessions work, and a message waits in the queue
// for it anyway. A session that was closed says so itself (Closed).
const ChannelLiveWindow = 5 * time.Minute

// channelVouchWindow is how long after the last poll a session's own hook
// events still speak for its channel: the terminal is open, only the runner is
// late. After that the runner is gone and the message would never be read.
const channelVouchWindow = 30 * time.Minute

// PolledLately reports whether the channel is live and not even late. Whoever
// chooses among sessions asks this first: a session that was killed without a
// word stays "live" for minutes and must not win over the one that replaced it.
func (s *Session) PolledLately(now time.Time) bool {
	return s.HasLiveChannel(now) && now.Sub(*s.ChannelSeenAt) < 30*time.Second
}

// HasLiveChannel reports whether messages can be expected to reach the session:
// it is not closed, nothing is known against its delivery, and its channel
// polled lately, or not so lately while the session itself still reports.
func (s *Session) HasLiveChannel(now time.Time) bool {
	if s == nil || s.Closed || s.DeliveryProblem != "" || s.ChannelSeenAt == nil {
		return false
	}
	silent := now.Sub(*s.ChannelSeenAt)
	return silent < ChannelLiveWindow || silent < channelVouchWindow && now.Sub(s.LastEventAt) < ChannelLiveWindow
}

// problemWindow: the runner repeats an open session's state every minute, so an
// older problem says nothing about now (the runner stopped, the machine is off).
const problemWindow = 3 * time.Minute

// Undeliverable says why messages do not reach a session that is open now;
// "" when nothing is known against it.
func (s *Session) Undeliverable(now time.Time) string {
	if s == nil || s.Closed || now.Sub(s.LastEventAt) > problemWindow {
		return ""
	}
	return s.DeliveryProblem
}

// Untouched reports whether the session was opened and nobody has given it
// anything to do yet: it told its start, maybe that it waits for input. It has no
// end of a turn, and is as free as one that has. One that asks for a permission
// in its first turn, or starts again after a resume, has begun.
func (s *Session) Untouched() bool {
	return s.EndedAt == nil && !s.Begun && s.LastTool == "" && (s.LastHook == HookSessionStart || s.LastHook == HookNotification)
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
	StartDir  string // see Place
	RepoRoot  string
	// Name is Claude Code's session name; empty keeps the previous value.
	Name     string
	LastTool string // empty keeps the previous value
	// LastHook is the hook event name of this event; empty keeps the previous.
	LastHook string
	// PluginVersion is the hook's plugin build; empty keeps the previous.
	PluginVersion string
	// DeliveryProblem replaces the stored one; empty clears it.
	DeliveryProblem string
	// TokenID claims the session for the token of the event, unless it is
	// already of another; MCPCaller is added to the known ones on the same
	// condition. Empty changes nothing.
	TokenID   string
	MCPCaller string
	Process   *Process // nil keeps the previous
	At        time.Time
	// Bind sets the binding; Unbind removes it. Both false keeps it.
	Bind    *Binding
	Unbind  bool
	EndedAt *time.Time // set by Stop/SessionEnd
	// Closed marks a SessionEnd (with EndedAt); Stop leaves it false.
	Closed bool
	// Reopen clears endedAt: an event after a Stop revives the session, except
	// Notification, SubagentStop and a compaction.
	Reopen bool
	Begun  bool // see Session.Begun; false keeps the stored value
}

// Binding is the task a session works on.
type Binding struct {
	TaskID  bson.ObjectID
	TaskKey string
	// ID is new with every claim. Zero: an event of a session that was bound before.
	ID bson.ObjectID
}

// AllowsArea reports whether the token that sent the event may see area.
// Events of unlimited tokens (the owner's) allow every area.
func (e *Event) AllowsArea(area string) bool {
	return !e.Scoped || areascope.Contains(e.ScopeAreas, area)
}
