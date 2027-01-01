package holds

import (
	"context"
	"fmt"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/rules"
)

// hold asks for the hold of a finding that is stored as holding, and stores it as held.
// The finding is the key, so every try gets the same mark, also a cleared one.
func (s *Sweeper) hold(ctx context.Context, fd *model.Finding, again bool) bool {
	look, cancel := context.WithTimeout(ctx, lookTime)
	defer cancel()
	mark, err := s.Release.HoldOnce(look, fd.ProjectID, &release.SystemHold{
		SHA: fd.SHA, Key: fd.ID.Hex(), By: "security scan", Reason: reason(fd),
	})
	if err != nil {
		s.warn(ctx, fd, "hold")
		s.stays(ctx, fd, model.HoldHolding)
		return false
	}
	if again { // an earlier try may have stored the mark and lost the answer, telling nobody
		s.Release.Announce(look, fd.ProjectID)
	}
	if _, err = s.Store.DecideHold(ctx, fd.ID, model.HoldHolding, model.Held, &mark.ID); err != nil {
		s.warn(ctx, fd, "store")
		s.stays(ctx, fd, model.HoldHolding) // to the back; nothing when the write did land
		return false
	}
	return true
}

// reason names the rule, the commit and the task, never the path or the line.
func reason(fd *model.Finding) string {
	return fmt.Sprintf("the security scan found a line that %s in commit %.8s: see %s", rules.Says(fd.Rule), fd.SHA, fd.TaskKey)
}
