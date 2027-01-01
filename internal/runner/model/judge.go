package model

import (
	"strings"
	"time"
)

// AskOwner is what a judge says when only the owner can decide.
const AskOwner = "ask"

// ApprovedByJudge is the ApprovalRecord.Via of a decision made by another
// model, or by its fixed rules, for a session without a sandbox around it.
const ApprovedByJudge = "judge"

// Judged reports whether a judge answers the requests of the run before a
// person does. A sandboxed session needs none: the owner allows everything in
// it (danger mode) or wants to be asked. In a saved folder the sandbox does not
// protect the files the session works on, so a judge looks there too.
func (r *Run) Judged() bool {
	if r.Danger || r.Orchestrator != nil || r.Review != nil {
		return false
	}
	return r.Mode == ModeHandsOn || (r.Mode == ModeAuto && (PipelineOf(r) == CodexPipeline || (r.InFolder() && PipelineOf(r) == SessionPipeline)))
}

// JudgeNote is the line under a decision: which model, and why.
func JudgeNote(name, reason string) string {
	if name == "" {
		name = "fixed rule"
	}
	return name + " · " + strings.Join(strings.Fields(reason), " ")
}

// LeftToOwner is the request that waits in the terminal of a hands-on run
// because its judge would not decide; nil when there is none.
func (r *Run) LeftToOwner() *ApprovalRecord {
	if r.Mode != ModeHandsOn || r.State != RunWaiting || r.WaitingAt == nil || r.CancelRequested || len(r.ApprovalLog) == 0 {
		return nil
	}
	// The judge records first and the run waits a moment later; an older record
	// is of a request the owner has answered.
	if last := &r.ApprovalLog[len(r.ApprovalLog)-1]; last.Decision == AskOwner && last.At.After(r.WaitingAt.Add(-time.Minute)) {
		return last
	}
	return nil
}
