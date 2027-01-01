package apps

import (
	"context"

	runnerhandlers "iamhero.dev/internal/runner/handlers"
)

// limitLines gives Today the weekly-limit warnings as text lines.
type limitLines struct{ w runnerhandlers.LimitWarner }

func (l limitLines) Lines(ctx context.Context) ([]string, error) {
	ws, err := l.w.ForTenant(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ws))
	for i := range ws {
		out = append(out, ws[i].TextOn())
	}
	return out, nil
}
