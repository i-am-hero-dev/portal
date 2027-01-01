package model

import (
	"slices"
	"strings"
)

// NameForTeam is what texts other members read (comments, history, a pull
// request) call the machine. In a shared workspace a machine's name is its
// owner's; in a personal one there is nobody to hide it from.
func (r *Runner) NameForTeam() string {
	if r.Owner() == r.TenantID {
		return r.Name
	}
	return "of a member"
}

// Owner is the person the run belongs to: only their machines take it and
// only they control it. A run made before shared tenants names nobody and
// belongs to the person whose tenant it is.
func (r *Run) Owner() string {
	if r.OwnerID != "" {
		return r.OwnerID
	}
	return r.TenantID
}

// CouldNotStart begins the reason of a run whose agent never started; such a
// run ends "cleaned" and is shown as failed.
const CouldNotStart = "could not start"

// OthersNeedsPR stands for the reason a branch has no pull request when
// another member reads it.
const OthersNeedsPR = "needs a pull request; the run's owner sees why"

// OthersNotDelivered is the same for commits that never left the machine.
const OthersNotDelivered = "not delivered; the run's owner sees why"

// SeenBy is the run as person may see it. Its state and result are the
// task's, so every member sees them. The machine, its folder, the Claude
// login, the session on it and what went wrong there are only the owner's: they are blank in the
// copy the others get, and Others is set.
func (r *Run) SeenBy(person string) *Run {
	if r.Owner() == person {
		return r
	}
	cp := *r
	cp.Others = true
	// Both are raw text of the runner or name a machine: paths, logins and
	// names cannot be picked out of them, so none of it is shown.
	// Only that the agent never started is kept: pages read the state from it.
	cp.Reason = ""
	if strings.HasPrefix(r.Reason, CouldNotStart) {
		cp.Reason = CouldNotStart
	}
	cp.Deliveries = slices.Clone(r.Deliveries)
	for i := range cp.Deliveries {
		switch why := cp.Deliveries[i].NeedsPR; {
		case strings.HasPrefix(why, "needs "):
			cp.Deliveries[i].NeedsPR = OthersNeedsPR
		case why != "":
			cp.Deliveries[i].NeedsPR = OthersNotDelivered
		}
	}
	cp.RunnerID, cp.PinnedRunnerID, cp.RunnerName = nil, nil, ""
	cp.SessionID, cp.ResumeSession, cp.KeeperSession, cp.LeaseEpoch = "", "", false, 0
	cp.Folder, cp.Profile, cp.Start, cp.TakeOverBy, cp.TakeOverAfter = "", "", nil, "", false
	cp.TaskData, cp.Goal = "", nil
	cp.TemplateSecrets, cp.SecretMarks = nil, nil
	cp.Approvals, cp.ApprovalLog = ApprovalSlot{}, nil
	return &cp
}
