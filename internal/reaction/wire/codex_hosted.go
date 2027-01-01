package wire

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// maxHosted is how many hosted sessions one review gets before an open session
// is asked: a second failure is hardly by chance.
const maxHosted = 2

// noBudget begins the problem of an attempt whose run the day budget, or the limit
// of backs, stopped
// between Pick and Ask. No session ran, so it is none of the maxHosted.
const noBudget = "it was not started, it has to wait: "

// HostedFirst has a hosted Codex session on the person's runner do the review.
// An open session of the person is asked only when the runner cannot.
type HostedFirst struct {
	Hosted interface {
		Ready(ctx context.Context, t *taskmodel.Task, sha string) error
		Start(ctx context.Context, in *runner.CommitReviewStart) error
		Stop(ctx context.Context, reviewID, runID bson.ObjectID, reason string) error
		Ended(ctx context.Context, runID bson.ObjectID) (string, error)
	}
	Tasks interface {
		GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
	}
	Open reaction.CodexSessions
	// Note says where the review of a commit starts, "" for nothing. nil: it never does.
	Note func(ctx context.Context, t *taskmodel.Task, repo, sha string) (string, error)
	// Requests keeps what an open session is asked. Needed with a Note.
	Requests Requests
	// Resolved adds the conflicts that the merge resolved to that note. nil: it does not.
	Resolved Resolutions
}

// Requests keeps the request of an attempt, see reaction.Store.KeepRequest.
type Requests interface {
	KeepRequest(ctx context.Context, id, runID bson.ObjectID, text string) (string, error)
}

var _ reaction.CodexSessions = (*HostedFirst)(nil)

// Pick names a run that Ask starts, or an open session. At the day budget of the
// reviews with no open session it returns *reaction.NotNow.
func (h *HostedFirst) Pick(ctx context.Context, r *reaction.Record) (string, error) {
	tried := 0
	for i := range r.Attempts {
		if _, hosted := runnermodel.CommitReviewerRun(r.Attempts[i].Session); hosted && !strings.HasPrefix(r.Attempts[i].Problem, noBudget) {
			tried++
		}
	}
	if tried >= maxHosted {
		return h.Open.Pick(ctx, r)
	}
	t, err := h.Tasks.GetByID(ctx, r.TaskID.Hex())
	if err != nil {
		return "", fmt.Errorf("load the task: %w", err)
	}
	err = h.Hosted.Ready(actor.WithOwner(ctx, r.OwnerID), t, r.SHA)
	var later *reaction.NotNow
	if errors.As(err, &later) {
		sid, perr := h.Open.Pick(ctx, r)
		if perr != nil || sid != "" {
			return sid, perr
		}
		return "", later
	}
	if refused(err) {
		return h.Open.Pick(ctx, r)
	}
	if err != nil {
		return "", fmt.Errorf("look for a hosted reviewer: %w", err)
	}
	return runnermodel.CommitReviewer(bson.NewObjectID()), nil
}

// Ask starts the run once and then says whether it can still give a verdict.
func (h *HostedFirst) Ask(ctx context.Context, r *reaction.Record, a *reaction.Attempt, text string) (string, error) {
	runID, hosted := runnermodel.CommitReviewerRun(a.Session)
	if !hosted {
		text, err := h.request(ctx, r, a, text)
		if errors.Is(err, reaction.ErrNotWaiting) {
			return "the review is not waited for any more", nil // it ended while the note was made
		}
		if err != nil {
			return "", err
		}
		return h.Open.Ask(ctx, r, a, text)
	}
	ctx = actor.WithOwner(ctx, r.OwnerID)
	t, err := h.Tasks.GetByID(ctx, r.TaskID.Hex())
	if err != nil {
		return "", fmt.Errorf("load the task: %w", err)
	}
	err = h.start(ctx, r, &runner.CommitReviewStart{RunID: runID, ReviewID: a.RunID, Task: t, SHA: r.SHA, Release: r.ForRelease})
	var later *reaction.NotNow
	if errors.As(err, &later) {
		return noBudget + later.Why, nil
	}
	if refused(err) {
		return "it was not started: " + err.Error(), nil
	}
	if err != nil {
		return "", fmt.Errorf("start the hosted review: %w", err)
	}
	return h.Hosted.Ended(ctx, runID)
}

// Drop stops the hosted run of the attempt.
func (h *HostedFirst) Drop(ctx context.Context, r *reaction.Record, a *reaction.Attempt) error {
	runID, hosted := runnermodel.CommitReviewerRun(a.Session)
	if !hosted {
		return h.Open.Drop(ctx, r, a)
	}
	return h.Hosted.Stop(ctx, a.RunID, runID, "nobody waits for its verdict any more")
}

// refused reports whether err is an answer that a repeat would get again.
func refused(err error) bool {
	var no *errx.Error
	return errors.As(err, &no) && (no.Kind() == errx.KindConflict || no.Kind() == errx.KindForbidden)
}
