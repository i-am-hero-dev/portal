package model

import (
	"crypto/sha256"
	"fmt"
	"slices"
)

// HeadChecks are the check runs of the commit that is about to be merged.
type HeadChecks struct {
	// Repo and SHA name the commit.
	Repo, SHA string
	// Passed are the names of those that passed.
	Passed []string
}

// MergeProof is how the scenarios of a task stand before a merge.
type MergeProof struct {
	Proven int
	// Open says of each scenario without a pass why, such as "S1 failed".
	Open []string
	// Later are the ids of those that can only be answered after the merge.
	Later []string
}

// ProofBeforeMerge says which scenarios that can be proven before a merge have no pass.
// Production checks and what a person does by hand come after it, a decided scenario is
// judged by the reviewer, and one that the working session added itself counts once
// somebody has judged it.
func (t *Task) ProofBeforeMerge(head *HeadChecks) MergeProof {
	var p MergeProof
	for i := range t.Scenarios {
		sc := &t.Scenarios[i]
		if sc.Decided() || sc.AddedDuringWork && t.VerdictOf(sc.ID) == nil {
			continue
		}
		switch sc.Tag {
		case "test", "command", "ui", "ci":
		default:
			p.Later = append(p.Later, sc.ID)
			continue
		}
		if why := t.openBeforeMerge(sc, head); why != "" {
			p.Open = append(p.Open, sc.ID+" "+why)
		} else {
			p.Proven++
		}
	}
	return p
}

// openBeforeMerge is why the scenario has no pass, "" when it has one. The word of the
// owner comes before every other evidence.
func (t *Task) openBeforeMerge(sc *Scenario, head *HeadChecks) string {
	v := t.VerdictOf(sc.ID)
	if v != nil && v.Verdict == VerdictRejected {
		return "was rejected"
	}
	if sc.Tag == "ci" {
		return openCI(sc, v, head)
	}
	if v != nil {
		return ""
	}
	at := slices.IndexFunc(t.LastAnswers, func(a ScenarioResult) bool { return a.ID == sc.ID }) //nolint:gocritic // a few answers
	if at < 0 {
		return "has no answer"
	}
	switch t.LastAnswers[at].Result {
	case "pass":
		return ""
	case "fail":
		return "failed"
	case "partial":
		return "passed only in part"
	}
	return "was not run"
}

// openCI goes by the checks of the very commit, not by the stored check, which may be of
// another one. For the same reason an acceptance counts only for the heads the pull
// requests had when it was given: a time cannot tell which commit the owner saw.
func openCI(sc *Scenario, v *ScenarioVerdict, head *HeadChecks) string {
	name, ok := ParseCIName(sc.Text)
	if ok && slices.Contains(head.Passed, name) {
		return ""
	}
	if v != nil {
		if v.AcceptedFor(head.Repo, head.SHA) {
			return ""
		}
		return "was accepted for another commit, so accept it again"
	}
	if !ok {
		return "names no check"
	}
	// Nothing bounds the name when it is saved, and the reason goes into a comment. The
	// reasons are compared too, so the digest tells one overlong name from another.
	if len([]rune(name)) > MaxCheckNameLen {
		return fmt.Sprintf("names a check of more than %d characters, which GitHub cannot have (digest %.6x)", MaxCheckNameLen, sha256.Sum256([]byte(name)))
	}
	return "has no passed check " + name + " on this commit"
}
