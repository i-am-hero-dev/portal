package mcpserver

import (
	"context"
	"errors"

	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// withNoSession is the advice when no session is listed: the limit of open pull requests is 0
// then. A text to settle and a back are no new start, as in mayStartNew; start_run refuses a
// text to settle, so only assign_task can ever give it out.
func (s *Server) withNoSession(ctx context.Context, t *taskmodel.Task, listed []string, sessionID string) string {
	pass, err := s.mayHandOut(ctx, t, sessionID)
	if errors.Is(err, taskread.ErrOwnReader) { // that is about this session: ask what a run is told
		pass, err = s.mayHandOut(ctx, t, "")
	}
	switch {
	case refusesText(err): // start_run would refuse it in the same way
		return "start_run refuses it too: " + err.Error()
	case err != nil:
		logctx.L(ctx, s.cfg.Logger).Warn("the text of a refused assignment", zap.String("task", t.Key), zap.Error(err))
		return "Whether the text of " + t.Key + " may go out could not be read, so what may take it now is not known: try again."
	case pass.Settle != nil:
		return "The text of " + t.Key + " was sent back: only the step to settle it goes out, by assign_task to a listed session, not by start_run. It waits until the owner lists a session in the orchestrator settings."
	}
	back, err := s.orchestrators.BackAmong(ctx, t, listed)
	switch {
	case err != nil:
		logctx.L(ctx, s.cfg.Logger).Warn("the back of a refused assignment", zap.String("task", t.Key), zap.Error(err))
		return "Whether a review sent " + t.Key + " back could not be read, so whether it may go now is not known: try again."
	case back != nil:
		return "The limit of open pull requests does not hold a back: use start_run."
	}
	if err := s.orchestrators.MayStartNewUnlisted(ctx, t); err != nil {
		return err.Error() + " start_run takes only work that the limit does not hold: a critical or approved task, or a back."
	}
	return "The limit of open pull requests does not hold this work: use start_run."
}

// refusesText is a refusal of the text itself, not a failed read.
func refusesText(err error) bool {
	var refused *errx.Error
	return errors.As(err, &refused) && refused.Kind() != errx.KindInternal
}
