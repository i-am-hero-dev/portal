package model

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"iamhero.dev/pkg/errx"
)

// The two answers to a pending tool request.
const (
	Allow = "allow"
	Deny  = "deny"
)

// Who settled a request (ApprovalRecord.Via).
const (
	ApprovedOnWeb    = "web"
	ApprovedByRule   = "project rule"
	ApprovedOwnTools = "always allowed in a run an orchestrator started"
	ApprovedOnRunner = "paired machine"
	// RefusedUnanswered is only ever a deny: see Run.Unanswered.
	RefusedUnanswered = "nobody answered in time"
)

// AnswerTime is how long a run that nobody sits beside, one an orchestrator started or a
// review, waits for a person to answer a request.
const AnswerTime = 15 * time.Minute

// UnansweredMessage tells the agent why its request was refused and how it
// goes on.
const UnansweredMessage = "Nobody answered this request within 15 minutes, so iamhero refused it. Do not send it again. Go on without it. " +
	"If the task cannot be finished without it, ask the owner for it with ask_owner and owner_hands (kind access) on the task, write there what is done, and end."

// UnansweredReviewMessage is the same for a session that only reads: it asks nobody.
const UnansweredReviewMessage = "Nobody answered this request within 15 minutes, so iamhero refused it. Do not send it again. " +
	"Go on without it, give your verdict and name in it what you could not read."

// QuestionTool asks the person something. Allowing it without the answers
// tells the agent nothing, so neither a rule nor a bare Allow settles it.
const QuestionTool = "AskUserQuestion"

// MaxApprovalLog bounds the decisions kept on one run document.
const MaxApprovalLog = 200

// RulesWith adds what this run may do without asking to the project's rules. It
// comes last, so a rule of the project that denies one of these tools wins.
func (r *Run) RulesWith(project []string) []string {
	if !r.unattended() {
		return project
	}
	return append(slices.Clone(project), ownToolRules...)
}

// SessionApproval identifies one pending request. Handle binds the exact
// journal source and tool input without putting tool arguments on the run.
type SessionApproval struct {
	Handle   string `json:"handle" bson:"handle"`
	Request  string `json:"request" bson:"request"`
	Tool     string `json:"tool" bson:"tool"`
	Decision string `json:"decision,omitempty" bson:"decision,omitempty"`
	// Since is when the hub first saw the request; a runner cannot say it.
	Since time.Time `json:"-" bson:"since,omitempty"`
	// Via is who decided, kept here because the log drops its oldest lines.
	Via string `json:"-" bson:"via,omitempty"`
	// Message goes to the agent with a deny, "" = the runner's own words.
	Message string `json:"message,omitempty" bson:"-"`
	// Reason is why the judge left the request to the owner.
	Reason string `json:"reason,omitempty" bson:"reason,omitempty"`
}

// ApprovalSlot is what the runner last reported as pending. It counts only
// while its epoch and session are still the ones of the run.
type ApprovalSlot struct {
	Epoch   int64             `bson:"epoch"`
	Session string            `bson:"session"`
	Pending []SessionApproval `bson:"pending"`
	// Left are the hashed ids of the requests a judge ever left to a person. It outlives Pending,
	// which the runner empties when a turn is cancelled.
	Left []string `bson:"left,omitempty"`
}

// ApprovalRecord is the audit line of one settled request. It is written in
// the same update as the decision, so there is no decision without a record.
// It never holds the tool's input: that may carry secrets.
type ApprovalRecord struct {
	Handle   string    `bson:"handle"`
	Tool     string    `bson:"tool"`
	Decision string    `bson:"decision"`
	Via      string    `bson:"via"`
	ActorID  string    `bson:"actorID"`
	Rule     string    `bson:"rule,omitempty"`
	IP       string    `bson:"ip,omitempty"`
	Device   string    `bson:"device,omitempty"`
	At       time.Time `bson:"at"`
}

// PendingApprovals are the requests of the current lease and session only.
func (r *Run) PendingApprovals() []SessionApproval {
	if r.Approvals.Epoch != r.LeaseEpoch || r.Approvals.Session != r.SessionID {
		return nil
	}
	return r.Approvals.Pending
}

// AnswerBy is when an open request is refused, zero when it waits as long as it
// takes.
func (r *Run) AnswerBy(a *SessionApproval) time.Time {
	if !r.unattended() && r.CommitReview == nil || a.Decision != "" || a.Since.IsZero() {
		return time.Time{}
	}
	return a.Since.Add(AnswerTime)
}

// UnansweredText is what the agent of this run is told of a request nobody answered.
func (r *Run) UnansweredText() string {
	if r.CommitReview != nil {
		return UnansweredReviewMessage
	}
	return UnansweredMessage
}

// Unanswered are the open requests whose time is over.
func (r *Run) Unanswered(now time.Time) []SessionApproval {
	var out []SessionApproval
	for _, a := range r.PendingApprovals() {
		if by := r.AnswerBy(&a); !by.IsZero() && !now.Before(by) {
			out = append(out, a)
		}
	}
	return out
}

// SettledApproval finds the newest audit line of a request, nil when it has none.
func (r *Run) SettledApproval(handle string) *ApprovalRecord {
	for i := len(r.ApprovalLog) - 1; i >= 0; i-- {
		if r.ApprovalLog[i].Handle == handle {
			return &r.ApprovalLog[i]
		}
	}
	return nil
}

// AgentLost: no answer reaches the agent behind the open requests until a Retry.
func (r *Run) AgentLost() bool { return r.KeeperIssue != "" }

// OutOfReach: the runner lost contact with that agent and a Retry can bring it
// back. Often only the connection broke, and the agent still waits for its
// answer. In every other case its requests are over.
func (r *Run) OutOfReach() bool {
	return r.KeeperIssue == KeeperLost && r.Pipeline != CodexPipeline && IsLive(r.State) && r.State != RunExited
}

// ApprovalBlock says why nobody can answer this run's requests now; "" when
// they can be answered.
func (r *Run) ApprovalBlock(offline bool) string {
	switch {
	case r.CancelRequested || r.TaskStop:
		return "The session is stopping."
	case r.OutOfReach():
		return "Not answered. If the agent still waits, you can answer it here after a Retry."
	case r.AgentLost():
		return "Not answered. This request is over."
	case offline || r.State == RunOffline:
		return "The runner is offline. You can answer when it is back."
	case r.State != RunRunning:
		return "The session is not running."
	}
	return ""
}

const (
	maxApprovalRules   = 50
	maxApprovalRuleLen = 200
)

// ParseApprovalRule splits "allow Bash(git status*)" into decision and pattern.
func ParseApprovalRule(line string) (decision, pattern string, err error) {
	decision, pattern, _ = strings.Cut(strings.TrimSpace(line), " ")
	decision, pattern = strings.ToLower(decision), strings.TrimSpace(pattern)
	if (decision != Allow && decision != Deny) || pattern == "" || strings.HasPrefix(pattern, "(") {
		return "", "", errx.Validation(fmt.Sprintf("approval rule %q must be \"allow Tool\" or \"deny Tool(argument*)\".", line))
	}
	// An unclosed "Tool(arg" would silently be read as a tool name.
	if strings.Contains(pattern, "(") != strings.HasSuffix(pattern, ")") {
		return "", "", errx.Validation(fmt.Sprintf("approval rule %q has an unmatched bracket.", line))
	}
	return decision, pattern, nil
}

// ParseApprovalRules reads the settings field: one rule per line, in order.
func ParseApprovalRules(text string) ([]string, error) {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		if utf8.RuneCountInString(line) > maxApprovalRuleLen {
			return nil, errx.Validation(fmt.Sprintf("an approval rule is longer than %d characters.", maxApprovalRuleLen))
		}
		decision, pattern, err := ParseApprovalRule(line)
		if err != nil {
			return nil, err
		}
		out = append(out, decision+" "+pattern)
	}
	if len(out) > maxApprovalRules {
		return nil, errx.Validation(fmt.Sprintf("at most %d approval rules per project.", maxApprovalRules))
	}
	return out, nil
}
