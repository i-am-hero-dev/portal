package holds

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/internal/secscan/model"
)

// giveUpAfter ends the asking about a commit that neither the line nor GitHub can place,
// such as one that a forced push took out of the branch.
const giveUpAfter = 7 * 24 * time.Hour

// judge decides what a pending finding is, and holds it when that is the decision.
func (s *Sweeper) judge(ctx context.Context, fd *model.Finding) bool {
	to, ok := s.verdict(ctx, fd)
	if to == "" {
		return s.stays(ctx, fd, model.HoldPending) && ok
	}
	// Only the write that takes it out of pending decides; the hold comes after it.
	won, err := s.Store.DecideHold(ctx, fd.ID, model.HoldPending, to, nil)
	if err != nil {
		s.warn(ctx, fd, "store")
		s.stays(ctx, fd, model.HoldPending) // to the back; nothing when the write did land
		return false
	}
	if !won || to != model.HoldHolding {
		return true
	}
	return s.hold(ctx, fd, false)
}

// verdict is the state the finding goes to, "" = it stays pending; ok is false after an
// error that the next sweep should not meet.
func (s *Sweeper) verdict(ctx context.Context, fd *model.Finding) (to string, ok bool) {
	if fd.TaskKey == "" { // it waits for none and has none: its project is gone
		return model.HoldUnknown, true
	}
	look, cancel := context.WithTimeout(ctx, lookTime)
	defer cancel()
	line, err := s.Lines.Get(look, fd.ProjectID)
	switch {
	case errors.Is(err, release.ErrNotFound):
		return model.HoldUnknown, true
	case err != nil: // an outage must not drop a hold, however old the finding is
		s.warn(ctx, fd, "release line")
		return "", false
	case line.Production == "" || !strings.EqualFold(line.Repo, fd.Repo):
		return model.HoldUnknown, true
	}
	if onLine(line, fd.SHA) {
		return model.HoldHolding, true
	}
	if s.live(look, fd, line.Production) {
		return model.HoldLive, true
	}
	// Also while the line is read again: the end must come for every commit nobody can place.
	if s.Now().Sub(fd.FoundAt) > giveUpAfter {
		return model.HoldUnknown, true
	}
	return "", true
}

// onLine: while Base is not Production the commits are being read again and prove nothing.
func onLine(l *releasemodel.Line, sha string) bool {
	return l.Base == l.Production && slices.ContainsFunc(l.Commits, func(c releasemodel.Commit) bool { return c.SHA == sha })
}

// live is true only when GitHub knows both commits and counts none between them.
func (s *Sweeper) live(ctx context.Context, fd *model.Finding, production string) bool {
	repo, err := s.GitHub.OpenScan(ctx, fd.TenantID, fd.ProjectID, fd.Repo)
	if err == nil {
		var total int
		var known bool
		_, total, known, err = repo.Between(ctx, production, fd.SHA, 1)
		if err == nil {
			return known && total == 0
		}
	}
	s.warn(ctx, fd, "github")
	return false
}
