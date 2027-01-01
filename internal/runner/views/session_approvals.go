package views

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
)

// shownDecisions is how many settled requests the panel lists.
const shownDecisions = 10

// longInput is where an argument counts as long.
const longInput = 200

// ApprovalsData is the approvals panel of a session page.
type ApprovalsData struct {
	RunID string
	Epoch int64
	Cards []service.ApprovalCard
	// Block says why no card can be answered now.
	Block string
	// Message is the outcome of a click that changed nothing. Pressed is the
	// id of the button behind it, "allow-<handle>" or "deny-<handle>".
	Message, Pressed string
	// Viewer is the signed-in person, shown as "you".
	Viewer string
	Log    []model.ApprovalRecord // newest first
	Total  int
	// Left waits in the terminal of a hands-on run: its judge would not decide.
	Left *model.ApprovalRecord
	// Where names that terminal and its machine.
	Where  string
	Danger bool
	// Lost: no answer reaches the agent that asked. Retry is then offered here
	// too, next to what the agent wanted. OutOfReach: that agent may still wait.
	Lost, OutOfReach bool
	// Stopped: the agent is known to have stopped. Neither: the session is over.
	Stopped bool
	Retry   MessagesData
	// Codex sends its own bookkeeping along with a request.
	Codex bool
}

// ApprovalsOf builds the panel from a stored snapshot.
func ApprovalsOf(s *service.SessionSnapshot, viewer string) ApprovalsData {
	d := ApprovalsData{RunID: s.Run.ID.Hex(), Epoch: s.Run.LeaseEpoch, Cards: s.Cards, Block: s.Run.ApprovalBlock(s.Offline), Viewer: viewer, Total: len(s.Run.ApprovalLog), Danger: s.Run.Danger, Left: s.Run.LeftToOwner(), Where: s.Run.TaskKey + " terminal on " + cmp.Or(s.Run.RunnerName, "your machine"), Codex: model.PipelineOf(s.Run) == model.CodexPipeline}
	if s.Offline {
		d.Left = nil // its machine is away, and the page says so
	}
	if d.Lost = len(d.Cards) > 0 && s.Run.AgentLost(); d.Lost {
		d.OutOfReach, d.Stopped = s.Run.OutOfReach(), s.Run.KeeperIssue == model.KeeperBlocked
		d.Retry = MessagesOf(s, viewer)
	}
	for i := d.Total - 1; i >= 0 && len(d.Log) < shownDecisions; i-- {
		d.Log = append(d.Log, s.Run.ApprovalLog[i])
	}
	return d
}

// Version changes whenever the panel would look different.
func (d *ApprovalsData) Version() string {
	raw, err := json.Marshal([]any{d.Epoch, d.Cards, d.Block, d.Total, d.Log, d.Left, d.Lost, d.OutOfReach, d.Stopped, d.Retry.retryLook()})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))[:16]
}

func (d *ApprovalsData) waiting() int {
	n := 0
	if d.Lost {
		return n
	}
	for i := range d.Cards {
		if d.Cards[i].Decision == "" {
			n++
		}
	}
	return n
}

// said tells a screen reader that the agent of an open page has stopped or is
// out of reach, or that it waits in its terminal.
func (d *ApprovalsData) said() string {
	if d.Left != nil {
		return "The judge left a request to you. Answer in the " + d.Where + "."
	}
	if !d.Lost || d.Retry.Retrying {
		return ""
	}
	switch {
	case d.OutOfReach:
		return "The connection to the agent is lost. What it asked for cannot be answered until a Retry."
	case d.Stopped:
		return "The agent stopped. What it asked for is over."
	}
	return "The session cannot go on. What it asked for is over."
}

// messageIn reports whether the message belongs in this card.
func (d *ApprovalsData) messageIn(c *service.ApprovalCard) bool {
	return d.Message != "" && strings.HasSuffix(d.Pressed, "-"+c.Handle)
}

// messageOnTop: the card that was answered is gone.
func (d *ApprovalsData) messageOnTop() bool {
	for i := range d.Cards {
		if d.messageIn(&d.Cards[i]) {
			return false
		}
	}
	return d.Message != ""
}

// settledID gives the line that replaced the buttons the id of the pressed
// one, so app.js moves the focus there.
func (d *ApprovalsData) settledID(c *service.ApprovalCard) string {
	if d.messageIn(c) {
		return d.Pressed
	}
	return c.Decision + "-" + c.Handle
}

func decisionWord(decision string) string {
	switch decision {
	case model.Allow:
		return "allowed"
	case model.AskOwner:
		return "left to you"
	}
	return "denied"
}

func decisionChip(decision string) string {
	switch decision {
	case model.Allow:
		return "t-s-green"
	case model.AskOwner:
		return "t-s-amber"
	}
	return "t-s-red"
}

// logChip is the chip of a past decision; "everything allowed" is not a green
// one.
func logChip(r *model.ApprovalRecord) string {
	switch {
	case r.Via == model.ApprovedByDanger:
		return "t-s-red"
	case r.Decision == model.AskOwner:
		return "t-s-out" // over: the open one stands above
	}
	return decisionChip(r.Decision)
}

// decidedBy says who decided and from where.
func decidedBy(r *model.ApprovalRecord, viewer string) string {
	parts := []string{r.Via}
	if r.Rule != "" {
		parts = append(parts, r.Rule)
	}
	switch {
	case r.ActorID == "", r.Via != model.ApprovedOnWeb && r.Via != model.ApprovedByDanger:
	case r.ActorID == viewer:
		parts = append(parts, "you")
	default:
		parts = append(parts, "member "+r.ActorID)
	}
	if r.Device != "" {
		parts = append(parts, r.Device)
	}
	if r.IP != "" {
		parts = append(parts, r.IP)
	}
	return strings.Join(parts, " · ")
}

// inputField is one argument of the tool call.
type inputField struct{ Name, Value string }

// approvalInput lists the arguments in full: a person approves what they see,
// so nothing is cut and invisible characters are spelled out.
func approvalInput(raw string) []inputField {
	var args map[string]any
	if json.Unmarshal([]byte(raw), &args) != nil {
		return []inputField{{Name: "input", Value: visible(raw)}}
	}
	out := make([]inputField, 0, len(args))
	for name, v := range args {
		text, ok := v.(string)
		if !ok {
			b, err := json.MarshalIndent(v, "", "  ")
			if err != nil {
				b = []byte("cannot be shown")
			}
			text = string(b)
		}
		out = append(out, inputField{Name: visible(name), Value: visible(text)})
	}
	// Short arguments first: a path must not hide below a long file body.
	sort.Slice(out, func(i, j int) bool {
		if a, b := len(out[i].Value) > longInput, len(out[j].Value) > longInput; a != b {
			return b
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// visible writes control and formatting characters as codes: a right-to-left
// mark could otherwise make a command read as a different one.
func visible(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			fmt.Fprintf(&b, "\\u%04X", r)
			continue
		}
		fmt.Fprintf(&b, "%c", r)
	}
	return b.String()
}
