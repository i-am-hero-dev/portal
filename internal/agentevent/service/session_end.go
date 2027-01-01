package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// backSince reports whether the session may be open again, whatever the end h
// says: it was heard of after the runner had looked.
func backSince(sess *model.Session, h *model.Hook) bool {
	return !h.ClosedAt.IsZero() && sess != nil && !sess.Closed && sess.LastEventAt.After(h.CheckedAt)
}

// freeClaims ends the claims of a session that is over, when it is certain whose
// they are; the others run out. sess is the session as it was before this event.
//
// Codex and Pi claim by session id, and the same session can be opened again:
// only what was claimed before it was closed goes, and only with the word of the
// runner that it was.
func (s *Service) freeClaims(ctx context.Context, sess *model.Session, h *model.Hook, now time.Time) error {
	if s.cfg.Releaser == nil || h.HookEvent != model.HookSessionEnd || h.ProcessGoesOn() {
		return nil
	}
	e := &taskmodel.EndedHolder{}
	if !h.ClosedAt.IsZero() {
		e.SessionID, e.At = h.SessionID, h.ClosedAt
		if e.At.After(now) {
			e.At = now
		}
	}
	caller, err := s.endedProcess(ctx, sess, h)
	if err != nil {
		return err
	}
	if caller != "" {
		e.Processes = []string{caller}
	}
	if e.SessionID == "" && caller == "" {
		return nil
	}
	if err := s.cfg.Releaser.ReleaseEnded(ctx, e); err != nil {
		return fmt.Errorf("release the claims of the ended session: %w", err)
	}
	return nil
}

// endedProcess is the claude process that ended with the session, "" when that
// is not certain. Claude Code claims as its process, and one process can run
// several sessions one after the other, as one session can run in several
// processes. So it is only the one the end names. An older plugin can name the
// session whose tool started this one: then that process has another open session,
// or this one never named it before.
func (s *Service) endedProcess(ctx context.Context, sess *model.Session, h *model.Hook) (string, error) {
	token, _, _ := strings.Cut(actor.FromContext(ctx, "").ID, "#")
	caller := model.MCPCaller(token + "#" + h.MCPSession)
	if sess == nil || sess.TokenID != token || !sess.MadeBy(caller) {
		return "", nil
	}
	other, err := s.cfg.Storage.RunsAnother(ctx, caller, h.SessionID)
	if err != nil {
		return "", err
	}
	if other {
		return "", nil
	}
	return caller, nil
}
