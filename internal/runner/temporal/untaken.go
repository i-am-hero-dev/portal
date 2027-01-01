package temporal

import (
	"context"
	"time"

	"go.temporal.io/sdk/activity"

	"iamhero.dev/internal/runner/model"
)

// Machines finds the machine that a queued run waited for, nil when there is none.
type Machines interface {
	ExpectedToTake(ctx context.Context, r *model.Run) (*model.Runner, error)
}

// SetMachines lets the reason of a run that nobody took name the machine.
func (a *Activities) SetMachines(m Machines) { a.machines = m }

// untaken adds to why a queued run is over what is known of its machine. The run ends
// also when that cannot be read.
func (a *Activities) untaken(ctx context.Context, r *model.Run, why string) string {
	if a.machines == nil || r.State != model.RunQueued {
		return why
	}
	rn, err := a.machines.ExpectedToTake(ctx, r)
	if err != nil {
		activity.GetLogger(ctx).Warn("which machine a run waited for", "run", r.ID.Hex(), "error", err.Error())
		return why
	}
	return why + ": " + whyUntaken(rn, a.timeFn())
}

// asksOften is longer than a machine with a free place goes without a request for work:
// one request is held open for 25 seconds.
const asksOften = 2 * time.Minute

// whyUntaken says what was seen of the machine that did not take a run. Why it did not is
// not known here, so causes are named as possible ones.
func whyUntaken(rn *model.Runner, now time.Time) string {
	switch {
	case rn == nil:
		return "no machine is paired"
	case rn.RevokedAt != nil:
		return rn.Name + " was revoked"
	}
	asked := rn.Name + " has not asked for work yet"
	if rn.LastLeaseAt != nil {
		asked = rn.Name + " last asked for work at " + rn.LastLeaseAt.UTC().Format("2006-01-02 15:04:05 UTC")
	}
	switch {
	case !rn.Online(now):
		return asked + " and is silent now: it may be asleep, switched off or without a network"
	case rn.LastLeaseAt == nil || now.Sub(*rn.LastLeaseAt) > asksOften:
		return asked + ", and it is online: it may have been asleep until now, or take no work (its log may say why)"
	}
	return asked + ", and it is online: the answer may have been lost, it may not be able to do this kind of run, or its login may be at the usage limit"
}
