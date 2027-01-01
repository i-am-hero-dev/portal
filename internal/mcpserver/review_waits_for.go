package mcpserver

import (
	"context"
	"errors"
	"strings"

	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// WaitsForIO is what a back waits for.
type WaitsForIO struct {
	Kind  string `json:"kind" jsonschema:"deploy or prod_window (a measurement on production)"`
	Ref   string `json:"ref,omitempty" jsonschema:"with deploy: the commit that has to be live"`
	Text  string `json:"text,omitempty" jsonschema:"what is measured, one line, max 200 characters; required with prod_window"`
	Until string `json:"until,omitempty" jsonschema:"YYYY-MM-DD or RFC3339, when it ends; required with prod_window"`
}

// reason reads the dates; the review checks the rest before it is stored.
func (w *WaitsForIO) reason() (*taskmodel.HeldReason, error) {
	if w == nil {
		return nil, nil //nolint:nilnil // it waits for nothing
	}
	until, err := tasksvc.ParseDate(w.Until)
	if err != nil {
		return nil, err
	}
	if until != nil && !until.After(utc.Now()) {
		return nil, errx.Validation("waits_for.until has to be in the future. Nothing was stored")
	}
	return &taskmodel.HeldReason{
		Kind: strings.TrimSpace(w.Kind), Ref: strings.ToLower(strings.TrimSpace(w.Ref)), Text: strings.Join(strings.Fields(w.Text), " "), Until: until,
	}, nil
}

// notHeld says why a back that waits for w does not put t on hold, "" when it does. Only
// a commit that is in the delivery record of the task and not live holds it, unless
// somebody lifted that hold.
func (s *Server) notHeld(ctx context.Context, t *taskmodel.Task, w *taskmodel.HeldReason) string {
	if w.Kind != taskmodel.HeldDeploy {
		return ""
	}
	if t.Passed(w) {
		return ", not on hold: that hold was lifted"
	}
	const unknown = ", not on hold: iamhero does not know that commit of this task"
	if s.cfg.Deliveries == nil {
		return unknown
	}
	d, err := s.cfg.Deliveries.Get(ctx, t.ID)
	var e *errx.Error
	if err != nil && (!errors.As(err, &e) || e.Kind() != errx.KindNotFound) {
		logctx.L(ctx, s.cfg.Logger).Warn("delivery of a back that waits not read", zap.String("task", t.Key), zap.Error(err))
		return ", and iamhero could not look whether it knows that commit: get_task says whether it is on hold"
	}
	live, known := d.CommitLive(w.Ref)
	switch {
	case !known:
		return unknown
	case live:
		return ", not on hold: that commit is live already"
	}
	return ""
}
