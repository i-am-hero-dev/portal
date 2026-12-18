package handlers

import (
	"context"

	apitokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/pkg/errx"
)

// RunSessions finds the agent session of a run. The runner reports it to the
// hub before the agent starts (it launches claude with that --session-id).
type RunSessions interface {
	RunSessionID(ctx context.Context, tenantID, runID string) (string, error)
}

// WithRuns lets run tokens poll their own agent's messages. Without it a
// run token is refused here.
func (h *Handler) WithRuns(runs RunSessions) *Handler {
	h.runs = runs
	return h
}

// checkRunToken keeps a run token to its own agent: the poll hands over and
// acks the messages it returns, so a run that could name any session could
// drain the owner's messages to other sessions. Other tokens and signed-in
// requests pass.
func (h *Handler) checkRunToken(ctx context.Context, sid string) error {
	tok := apitokenhandlers.TokenFromContext(ctx)
	if tok == nil || !tok.IsRun() {
		return nil
	}
	if h.runs == nil {
		return errx.Forbidden("a run token cannot read agent messages here")
	}
	own, err := h.runs.RunSessionID(ctx, tok.TenantID, tok.RunID)
	if err != nil {
		return err
	}
	if own == "" || own != sid {
		// Also the case for the first poll if it beats the runner's report
		// of the session; the runner polls again a few seconds later.
		return errx.Forbidden("a run token reads only its own agent's messages")
	}
	return nil
}
