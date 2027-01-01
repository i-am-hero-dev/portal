package views

import (
	"fmt"
	"strings"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
)

// sessionLine is one row of the stored events.
type sessionLine struct {
	ID          string
	Seq         int64
	At          time.Time
	Label, Tool string
	Text        string
	Long        bool   // it may be folded: see .t-clip in static/js/handlers.js
	Cut         string // why the text is not whole
	// Markdown: the text is what the agent wrote for a person.
	Failed, Agent, Markdown bool
	// Whole: it is the answer of the run and never folded.
	Whole bool

	kind agent.EventKind
	// openedAt is the Seq of the event that made it Whole: a page from before
	// that has the row folded.
	openedAt int64
	// under are the Seq of older rows that are not shown: a gap found before
	// one of them stands under this one.
	under []int64
}

// goalUnsupported is what the runner reports once for a Codex session. It is
// how Codex works, not a failure.
const goalUnsupported = "unsupported"

// requestClosed is what the agent library adds when it loses an agent that
// waits for a decision, also when only the connection broke and the request is
// still open. Whether it is over stands in the Approvals panel.
const requestClosed = "; its request is closed, a retry asks again"

func (l *sessionLine) describe(e *agent.Event) {
	if !e.Time.IsZero() {
		l.At = e.Time.UTC()
	}
	l.Label = strings.ReplaceAll(string(e.Kind), "_", " ")
	l.Text = e.Text
	switch {
	case e.Tool != nil:
		l.Tool = e.Tool.Name
		l.Text = strings.TrimSpace(e.Tool.Output)
		l.Failed = e.Tool.IsError
	case e.Turn != nil:
		l.Text = e.Turn.Text
		l.Markdown = e.Kind == agent.EventTurnEnd
		l.Failed = e.Turn.IsError
	case e.Approval != nil:
		a := e.Approval
		l.Text = strings.TrimSpace(strings.Join([]string{a.Tool, a.Description, a.Outcome, a.Message}, " "))
	case e.Task != nil:
		l.Text = strings.TrimSpace(strings.Join([]string{e.Task.Description, e.Task.Status, e.Task.Summary}, " "))
	case e.Kind == agent.EventIntervention:
		l.Text = strings.Replace(e.Text, requestClosed, "", 1)
	case e.Goal != nil:
		l.Text = fmt.Sprintf("version %d · %s", e.Goal.Version, goalMethod(e.Goal.Method))
	case e.Kind == agent.EventText:
		l.Agent, l.Markdown = true, true
		l.Label = "◆ agent"
	case e.Kind == agent.EventStarted && e.Resumed:
		l.Label = "resumed"
	case e.Detached:
		l.Label = "detached"
	}
	if e.Kind == agent.EventGoal && e.Err == goalUnsupported {
		l.Text = "Codex got its task at the start. A later change of the goal does not reach it."
		return
	}
	if e.Err != "" {
		l.Failed = true
		sep := " "
		if l.Markdown {
			sep = "\n\n" // a code block at the end of the text stays closed
		}
		l.Text = strings.TrimSpace(l.Text + sep + e.Err)
	}
	if l.Label == "" {
		l.Label = "event"
	}
}
