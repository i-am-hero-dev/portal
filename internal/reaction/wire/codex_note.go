package wire

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
)

// noteWait bounds the lookup for an open session: a slow GitHub must leave the look the
// time to keep and send the plain request.
const noteWait = 20 * time.Second

// start starts the run with the note on its merge. The note only says where to start, so
// the run goes without it when it cannot be made or no runner can pass a brief on.
func (h *HostedFirst) start(ctx context.Context, r *reaction.Record, in *runner.CommitReviewStart) error {
	noted := false
	if h.Note != nil && !r.ForRelease && r.Review != tasktier.ReviewSecurity {
		in.Note = func(ctx context.Context) string {
			note, err := h.Note(ctx, in.Task, r.Repo, r.SHA)
			if err != nil {
				logctx.L(ctx, zap.L()).Warn("a review starts without the note on its merge", zap.String("sha", r.SHA), zap.Error(err))
				return ""
			}
			noted = note != ""
			return note
		}
	}
	err := h.Hosted.Start(ctx, in)
	if noted && refused(err) {
		in.Note, in.Brief = nil, ""
		return h.Hosted.Start(ctx, in)
	}
	return err
}

// request is what the open session of the attempt is asked. It is put together and kept
// once, so that every send has one text, also when the approval changes meanwhile.
func (h *HostedFirst) request(ctx context.Context, r *reaction.Record, a *reaction.Attempt, text string) (string, error) {
	if a.Request != "" {
		return a.Request, nil
	}
	if h.Note == nil || r.ForRelease || r.Review == tasktier.ReviewSecurity || !a.KeepsRequest {
		return text, nil
	}
	kept, err := h.Requests.KeepRequest(ctx, r.ID, a.RunID, h.noted(ctx, r, text))
	if err != nil {
		return "", fmt.Errorf("keep the request: %w", err)
	}
	return kept, nil
}

// noted puts the note before the request. The note only says where to start, so the
// request stays plain when it cannot be made.
func (h *HostedFirst) noted(ctx context.Context, r *reaction.Record, text string) string {
	lookup, stop := context.WithTimeout(ctx, noteWait) // for the note and the patch
	defer stop()
	t, err := h.Tasks.GetByID(actor.WithOwner(ctx, r.OwnerID), r.TaskID.Hex())
	var note string
	if err == nil {
		note, err = h.Note(lookup, t, r.Repo, r.SHA)
	}
	if err != nil {
		logctx.L(ctx, zap.L()).Warn("a review is asked without the note on its merge", zap.String("sha", r.SHA), zap.Error(err))
		return text
	}
	if note == "" || !fits(note+"\n\n"+text) {
		return text
	}
	if h.Resolved == nil {
		return note + "\n\n" + text
	}
	outcome, patch := h.Resolved.Of(lookup, t, r.OwnerID, r.Repo, r.SHA)
	return quoted(note, text, outcome, patch)
}
