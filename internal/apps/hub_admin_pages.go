package apps

import (
	"context"

	adminiface "iamhero.dev/internal/admin"
	"iamhero.dev/internal/admin/model"
	"iamhero.dev/internal/page"
)

// pageModerator lets the admin page switch published pages off through the
// page service. It is an adapter so the admin package does not import the
// pages one.
type pageModerator struct{ svc *page.Service }

var _ adminiface.PageModerator = pageModerator{}

func (m pageModerator) DisablePage(ctx context.Context, slug, reason string) (string, error) {
	p, err := m.svc.DisablePage(ctx, slug, reason)
	if err != nil {
		return "", err
	}
	return p.Title, nil
}

func (m pageModerator) EnablePage(ctx context.Context, slug string) error {
	return m.svc.EnablePage(ctx, slug)
}

func (m pageModerator) DisableAccount(ctx context.Context, tenantID, reason string) (int64, error) {
	return m.svc.DisableAccount(ctx, tenantID, reason)
}

func (m pageModerator) EnableAccount(ctx context.Context, tenantID string) (int64, error) {
	return m.svc.EnableAccount(ctx, tenantID)
}

func (m pageModerator) Takedowns(ctx context.Context) ([]model.Takedown, error) {
	list, err := m.svc.ListTakedowns(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]model.Takedown, 0, len(list))
	for _, t := range list {
		label := t.Title
		if t.Scope == page.ScopePage && label != "" {
			label += " (" + t.Value + ")"
		}
		out = append(out, model.Takedown{Scope: t.Scope, Value: t.Value, Label: label, Reason: t.Reason, At: t.At})
	}
	return out, nil
}
