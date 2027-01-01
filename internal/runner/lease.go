package runner

import (
	"context"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// ErrStaleEpoch distinguishes permanent fencing from a missing run or transient failure.
var ErrStaleEpoch = errx.Conflict("stale epoch")

// ErrRunMoved: another report moved the run between the read and the write.
var ErrRunMoved = errx.Conflict("the run changed meanwhile")

// CheckLease also rejects late requests between workflow deadline checks.
func CheckLease(ctx context.Context, r *model.Run) error {
	epoch, _ := proto.LeaseEpoch(ctx)
	if epoch != r.LeaseEpoch || r.State == model.RunOffline {
		return ErrStaleEpoch
	}
	// Exit ends heartbeats. The existing cleanup deadline now applies.
	if r.KeeperSession && r.State != model.RunExited &&
		(r.LastBeatAt == nil || !utc.Now().Before(r.LastBeatAt.Add(model.ReadoptionTimeout))) {
		return ErrStaleEpoch
	}
	return nil
}
