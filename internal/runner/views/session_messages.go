package views

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
)

// shownMessages is how many sent messages the panel lists; the newest
// openMessages of them are in view, the rest folded.
const (
	shownMessages = 10
	openMessages  = 3
)

// agentStarting is the Block of a session whose runner has not opened the
// command list yet. The text field is there already: only Send has to wait.
const agentStarting = "The agent is starting."

const (
	chipAmber = "t-s-amber"
	chipRed   = "t-s-red"
)

// MessagesData is the panel for writing to a session and for continuing one
// that lost its agent.
type MessagesData struct {
	RunID string
	Epoch int64
	// NextID names the message the form will send: the same form sent twice is
	// one message.
	NextID string
	// Block says why no message can be sent now; "" shows the send button.
	Block string
	// Needs is the reason a person has to act; "" when the session is fine.
	Needs string
	// EndsAt is when iamhero ends the session by itself, zero when it does not.
	// Final: nothing can make it go on before that.
	EndsAt time.Time
	Final  bool
	// RetryBlock says why it cannot be continued; Retrying: a retry is on
	// its way.
	RetryBlock string
	Retrying   bool
	// Compose shows the text field. It stays once shown, so a session that
	// ends does not take a half-written message with it.
	Compose bool
	Sent    []proto.SessionCommand // newest first
	Total   int
	Viewer  string
	// Error is why the last press changed nothing; Draft is its text.
	Error, Draft string
	// Ready: this refresh brings Send to a page that waited for the agent.
	Ready bool
}

// MessagesOf builds the panel from a stored snapshot.
func MessagesOf(s *service.SessionSnapshot, viewer string) MessagesData {
	d := MessagesData{RunID: s.Run.ID.Hex(), Epoch: s.Run.LeaseEpoch, NextID: bson.NewObjectID().Hex(), Block: s.Run.MessageBlock(s.Offline), Total: len(s.Sent), Viewer: viewer}
	d.Compose = d.Block == ""
	if d.Compose && s.Starting {
		d.Block = agentStarting
	}
	if s.Run.RecoveryLabel() != "" {
		d.Needs, d.RetryBlock = model.RecoveryReason(s.Run.KeeperIssue), s.Run.RetryBlock(s.Offline)
	}
	if d.EndsAt = s.Run.GiveUpAt(); !d.EndsAt.IsZero() {
		d.Final = d.Needs != "" && s.Run.KeeperIssue != model.KeeperLost && s.Run.KeeperIssue != model.KeeperBlocked
	}
	for i := d.Total - 1; i >= 0 && len(d.Sent) < shownMessages; i-- {
		d.Sent = append(d.Sent, s.Sent[i])
	}
	if n := len(d.Sent); n > 0 && d.Needs != "" {
		last := d.Sent[0]
		d.Retrying = last.Kind == proto.CommandRetry && (last.State == proto.CommandQueued || last.State == proto.CommandSending)
	}
	return d
}

// unless ends the sentence that names EndsAt.
func (d *MessagesData) unless() string {
	switch {
	case d.Final:
		return "."
	case d.Needs == "":
		return ", unless its computer is back by then."
	}
	return ", unless it is working again by then."
}

// shown reports whether there is anything to say: a session that never took
// messages and ended has no panel, only its place for later updates.
func (d *MessagesData) shown() bool {
	return d.Compose || d.Needs != "" || !d.EndsAt.IsZero() || d.Total > 0
}

// Version changes whenever the panel would look different. It starts with
// whether the text field is on the page: 0 no, 1 yes, 2 yes and waiting for
// the agent to start.
func (d *MessagesData) Version() string {
	raw, err := json.Marshal([]any{d.Epoch, d.Block, d.Needs, d.RetryBlock, d.EndsAt, d.Retrying, d.Total, d.Sent})
	if err != nil {
		return ""
	}
	field := "0"
	switch {
	case d.Compose && d.Block == agentStarting:
		field = "2"
	case d.Compose:
		field = "1"
	}
	return field + fmt.Sprintf("%x", sha256.Sum256(raw))[:16]
}

// retryLook is everything a drawn Retry depends on.
func (d *MessagesData) retryLook() []any {
	return []any{d.Needs, d.RetryBlock, d.EndsAt, d.Retrying}
}

// quiet leaves out the refusal, which stands at the button that was pressed.
func (d MessagesData) quiet() MessagesData { //nolint:gocritic // templ passes it by value
	d.Error = ""
	return d
}

// MessagesUpdate is what a refresh changes in the panel.
type MessagesUpdate struct {
	// Whole: redraw everything, because the text field appears. Parts: only
	// what surrounds the field, so a message being written stays.
	Whole, Parts bool
}

// Refresh compares the panel with the version the page shows.
func (d *MessagesData) Refresh(had string) MessagesUpdate {
	waited := strings.HasPrefix(had, "2")
	hadField := waited || strings.HasPrefix(had, "1")
	d.Ready = waited && d.Block == ""
	if hadField {
		d.Compose = true
	}
	if had == d.Version() {
		return MessagesUpdate{}
	}
	return MessagesUpdate{Whole: !hadField, Parts: hadField}
}

// commandState is the word, the chip colour and the explanation of a state.
// Anything not known to have arrived says so in full. working: the agent is
// there to read what it was given.
func commandState(c *proto.SessionCommand, working bool) (word, chip, note string) {
	switch c.State {
	case proto.CommandQueued:
		return "queued", chipAmber, "Waiting for the runner to take it."
	case proto.CommandSending:
		return "sending", chipAmber, "The runner has it."
	case proto.CommandDelivered:
		if c.Kind == proto.CommandRetry {
			return "delivered", "t-s-green", "The agent is back."
		}
		if !working {
			return "delivered", chipAmber, "The agent was given it, but has not said that it read it."
		}
		return "delivered", chipAmber, "The agent reads it after its current step."
	case proto.CommandExecuted:
		return "executed", "t-s-green", ""
	case proto.CommandExpired:
		return "not sent", chipRed, "The runner did not take it in 5 minutes."
	case proto.CommandCancelled:
		if c.Kind == proto.CommandGoalTurn {
			return "not sent", chipAmber, "A take-over or a stop came first, so the agent did not get this turn."
		}
		return "not sent", chipRed, "The session stopped before the runner took it."
	case proto.CommandFailed:
		if c.Kind == proto.CommandRetry {
			return "failed", chipRed, "The runner could not bring the agent back. Nothing was sent to it; the runner's log says why."
		}
		return "failed", chipRed, "The agent did not take it."
	}
	return "uncertain", chipAmber, "Nobody confirmed it. The agent may or may not have it, and it is not sent again by itself. Check the events below before you repeat it."
}

// blocked is the line in place of the send button.
func (d *MessagesData) blocked() string {
	if d.Block == agentStarting {
		return d.Block + " You can send in a few seconds."
	}
	if d.Needs != "" && d.RetryBlock == "" && !d.Retrying {
		return d.Block + " Press Retry above to go on."
	}
	return d.Block + " No message can be sent."
}

// said describes the newest message in a few words; an error speaks for itself.
func (d *MessagesData) said() string {
	if d.Ready && len(d.Sent) == 0 {
		return "You can send now."
	}
	if d.Error != "" || len(d.Sent) == 0 {
		return ""
	}
	what := "Message "
	switch d.Sent[0].Kind {
	case proto.CommandRetry:
		what = "Retry "
	case proto.CommandGoalTurn:
		what = "Turn for the new goal "
	}
	word, _, _ := commandState(&d.Sent[0], d.Block == "")
	return what + word
}

// commandFrom names the sender.
func commandFrom(c *proto.SessionCommand, viewer string) string {
	switch c.By {
	case "":
		return ""
	case viewer:
		return "you"
	case service.ByMCP:
		return "through MCP"
	}
	return "member " + c.By
}
