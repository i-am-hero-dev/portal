package reaction

import (
	"context"
	"errors"
	"fmt"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// apart: the commit is still the last one of an open pull request, so no other commit took
// its place. The word about a push may be on its way, and that the newest commit was made
// on this one does not tell whose push it was: so GitHub is asked. Without access to it, or
// while it cannot be read (err), the record counts.
func (p *Planner) apart(ctx context.Context, t *taskmodel.Task, w *work, sha string) (bool, error) {
	for _, number := range w.prs[sha] {
		if p.GitHub == nil {
			return true, nil
		}
		live, err := p.GitHub.Head(ctx, t.TenantID, w.repo, number)
		if errors.Is(err, delivery.ErrNoAccess) {
			return true, nil
		}
		if err != nil {
			return true, fmt.Errorf("read pull request #%d of %s: %w", number, w.repo, err)
		}
		if live.State == deliverymodel.PROpen && live.SHA == sha {
			return true, nil
		}
	}
	return false, nil
}
