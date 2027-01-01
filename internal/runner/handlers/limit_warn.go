package handlers

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/limitwarn"
	"iamhero.dev/internal/runner/views"
	"iamhero.dev/pkg/logctx"
)

// LimitWarner gives the tenant's profiles that are forecast to run out of
// their weekly limit; *limitwarn.Service.
type LimitWarner interface {
	ForTenant(ctx context.Context) ([]limitwarn.Warning, error)
}

// SetLimitWarnings turns on the weekly-limit warning on Settings -> Runners.
func (h *Handler) SetLimitWarnings(w LimitWarner) { h.limitWarns = w }

// warningTexts is the warning text of each profile, by runner id and profile
// name (see views.WarningKey). A failing read shows no warning rather than
// breaking the runners page: the warning is a help, not the page's job.
func (h *Handler) warningTexts(ctx context.Context) map[string]string {
	if h.limitWarns == nil {
		return nil
	}
	ws, err := h.limitWarns.ForTenant(ctx)
	if err != nil {
		logctx.L(ctx, h.log).Warn("limit warnings for the runners page", zap.Error(err))
		return nil
	}
	out := make(map[string]string, len(ws))
	for i := range ws {
		out[views.WarningKey(ws[i].RunnerID, ws[i].Profile)] = ws[i].Text()
	}
	return out
}

// LimitWarnings is the warning source, nil when it is off; Today uses it too.
func (h *Handler) LimitWarnings() LimitWarner { return h.limitWarns }
