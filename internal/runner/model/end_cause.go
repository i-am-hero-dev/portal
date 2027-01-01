package model

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/i-am-hero-dev/agents/agent"
)

// CauseField is the stored name of CommitReview.Cause.
const CauseField = "reviewCommit.cause"

// plainTool is a tool name that is safe to say on a task: the runner sends it.
var plainTool = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,100}$`)

// EndCause says what a review that gave no verdict stopped at. trail are the events of the
// run that SessionStore.EndTrail reads. Of a request only the tool's name is told: its input
// and what a judge wrote of it can hold secrets.
func EndCause(r *Run, trail []SessionEvent) string {
	switch asked, open := unanswered(r, trail); {
	case open:
		return asked.cause(r)
	case r.EndedAtLimit():
		if said := strings.TrimPrefix(r.Reason, "usage limit: "); said != "" {
			return "its login was at the usage limit: " + said
		}
		return "its login was at the usage limit"
	case r.KeeperIssue == KeeperExpired:
		return "its computer was lost"
	}
	return cmp.Or(r.Reason, "its session ended without one")
}

// RequestHash is the id of a request as the journal stores it: ids are untrusted text.
func RequestHash(id string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(id))) }

// waiting is a request that nobody answered so far.
type waiting struct {
	id, tool string
	ended    bool // its turn has ended
}

// cause names the tool only when its name is one, and the judge only when it left this request.
func (q waiting) cause(r *Run) string {
	tool := "a tool"
	if plainTool.MatchString(q.tool) {
		tool = "the tool " + q.tool
	}
	if slices.Contains(r.Approvals.Left, q.id) {
		return "the judge left its request for " + tool + " to a person, and nobody answered"
	}
	return "it waited for a person to allow " + tool + ", and nobody answered"
}

// unanswered is the newest request that nobody answered and that the agent
// did not get past: no turn that succeeded, and no work after a turn that failed. "" when
// its name was cut off. A payload that was cut does not decode; a shortened one does.
func unanswered(r *Run, trail []SessionEvent) (asked waiting, open bool) {
	rows := slices.Clone(trail)
	slices.SortStableFunc(rows, func(a, b SessionEvent) int { return cmp.Compare(a.Seq, b.Seq) })
	var all []waiting
	for i := range rows {
		var e agent.Event
		decoded := json.Unmarshal([]byte(rows[i].Payload), &e) == nil
		id := rows[i].Request
		same := func(q waiting) bool { return q.id == id }
		name := rows[i].Tool
		if decoded && e.Approval != nil {
			name = e.Approval.Tool
		}
		switch agent.EventKind(rows[i].Kind) {
		case agent.EventApproval:
			all = append(slices.DeleteFunc(all, same), waiting{id: id, tool: name})
		case agent.EventApprovalDone:
			// What cannot be read counts as answered: better no cause than a wrong one.
			if !decoded || e.Approval == nil || !slices.Contains([]string{"cancelled", "timeout", "error"}, e.Approval.Outcome) {
				all = slices.DeleteFunc(all, same)
			} else if j := slices.IndexFunc(all, same); j >= 0 {
				all[j].tool = cmp.Or(all[j].tool, name)
			}
		case agent.EventTurnEnd:
			if !decoded || e.Turn == nil || !e.Turn.IsError {
				all = nil
				continue
			}
			all = slices.DeleteFunc(all, func(q waiting) bool { return q.ended })
			for j := range all {
				all[j].ended = true
			}
		case agent.EventStarted, agent.EventAccepted: // the session goes on
			all = slices.DeleteFunc(all, func(q waiting) bool { return q.ended })
		}
	}
	// An answer that the hub has and whose end never came from the runner.
	for _, a := range r.Approvals.Pending {
		if a.Decision != "" {
			all = slices.DeleteFunc(all, func(q waiting) bool { return q.id == RequestHash(a.Request) })
		}
	}
	if len(all) == 0 {
		return waiting{}, false
	}
	return all[len(all)-1], true
}
