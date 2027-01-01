package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"time"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// checkAwaySession: a session is given only what its key is known to allow, whoever gives
// it, and a run gives nothing to one that is gone. use is orchmodel.UseTasks or UseReviews.
func (s *Server) checkAwaySession(ctx context.Context, sessionID, use string) error {
	if sessionID == "" || s.cfg.Sessions == nil {
		return nil
	}
	r, err := s.cfg.Sessions.GetSession(ctx, sessionID)
	switch {
	case errors.Is(err, agentevent.ErrSessionNotFound):
		if use == orchmodel.UseReviews { // the hold of a review would wait for nobody
			return errx.NotFound("no session " + sessionID + " has reported; no review was started")
		}
		return nil // the caller says what is wrong with it
	case err != nil:
		return fmt.Errorf("read whether the session can take work: %w", err)
	case use == orchmodel.UseTasks && r.NoWork, use == orchmodel.UseReviews && r.NoReview:
		return errx.Forbidden("session " + sessionID + " may not be given this: " + keyOf(r) + "; nothing was done")
	}
	if since := r.GoneSince(utc.Now()); isOrchestrator(ctx) && !since.IsZero() {
		return errx.Conflict(fmt.Sprintf("session %s is gone since %s: no sign of life; nothing was done", sessionID, since.UTC().Format(time.RFC3339)))
	}
	return nil
}

func keyOf(r *eventmodel.SessionRow) string {
	switch {
	case r.KeyUnknown:
		return "the key it reports with is not known yet"
	case r.KeyRole != "":
		return "it reports with a key of the role " + r.KeyRole
	}
	return "its key lacks the scope"
}
