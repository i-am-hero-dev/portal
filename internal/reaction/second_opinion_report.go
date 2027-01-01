package reaction

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// OfReport is Missing for a report, which is of no commit: why the session that reads it is of
// no other model than the work, "" when it is. session "" = the one behind the actor.
func (s *SecondOpinion) OfReport(ctx context.Context, t *taskmodel.Task, actorID, session string, at time.Time) (string, error) {
	if session == "" {
		_, session, _ = strings.Cut(actorID, "#")
	}
	if strings.HasPrefix(session, "codex-") {
		return s.codexOnReport(ctx, t, session, at)
	}
	if runID, hosted := runnermodel.CommitReviewerRun(session); hosted && s.Picked != nil {
		if picked, err := s.Picked(ctx, t, runID); err != nil || picked {
			return "", err
		}
	}
	model, err := s.lastModel(ctx, actorID, session, at)
	if err != nil {
		return "", err
	}
	if model == "" {
		return "iamhero does not know the model of the reviewing session. A Codex session can review it", nil
	}
	authors, err := s.Workers.Authors(ctx, &Record{TaskID: t.ID, CreatedAt: at, OfReport: true})
	if errors.Is(err, ErrAuthorUnknown) {
		return "iamhero does not know which models did the work, so it may be the reviewer's own (" + model + "): start a hosted review", nil
	}
	if err != nil {
		return "", fmt.Errorf("find the models that did the work: %w", err)
	}
	if hasFamily(authors.Main, model) {
		return "the reviewer's model (" + model + ") did the work too, so another model has to review it", nil
	}
	return "", nil
}

// codexOnReport: an open Codex session reads a report only when the authors are known to be of
// another family; no record of Codex work proves nothing. A run that iamhero started reads it.
func (s *SecondOpinion) codexOnReport(ctx context.Context, t *taskmodel.Task, session string, at time.Time) (string, error) {
	worked, err := s.codexWorked(ctx, t)
	if err != nil {
		return "", err
	}
	if worked {
		return "a Codex session did part of the work, so another model has to review it", nil
	}
	if runID, hosted := runnermodel.CommitReviewerRun(session); hosted && s.PickedCodex != nil {
		if picked, err := s.PickedCodex(ctx, t, runID); err != nil || picked {
			return "", err
		}
	}
	a, err := s.Workers.Authors(ctx, &Record{TaskID: t.ID, CreatedAt: at, OfReport: true})
	if errors.Is(err, ErrAuthorUnknown) {
		return "iamhero does not know which models did the work, so it may be Codex's own: start a hosted review", nil
	}
	if err != nil {
		return "", fmt.Errorf("find the models that did the work: %w", err)
	}
	isCodex := func(m string) bool { return vendorFamily(m) == codexModel }
	if slices.ContainsFunc(slices.Concat(a.Main, a.Helpers), isCodex) {
		return "Codex did part of the work, so another model has to review it", nil
	}
	return "", nil
}

// lastModel is the model of the last answer of the session up to at; "" = not known.
// A session that the hooks do not know by its own id is looked for by the actor.
func (s *SecondOpinion) lastModel(ctx context.Context, actorID, session string, at time.Time) (string, error) {
	ids := []string{session}
	if session == "" || strings.HasSuffix(actorID, "#"+session) { // the actor is that session
		found, err := s.Workers.Activity.SessionOfActor(ctx, actorID, at)
		if err != nil {
			return "", err
		}
		if found != "" {
			ids = []string{found}
		}
	}
	used, err := s.Workers.Usage.UsageBySessions(ctx, ids, eventmodel.UsageRange{From: time.Unix(0, 0)})
	if err != nil {
		return "", fmt.Errorf("load the models of the reviewer: %w", err)
	}
	return lastAnswer(used, at), nil
}

// lastAnswer is the model of the newest answer of the main thread up to at.
func lastAnswer(used []eventmodel.SessionUsage, at time.Time) string {
	var last eventmodel.UsageEntry
	for i := range used {
		for _, u := range used[i].Usage {
			if !u.Sidechain && !u.At.After(at) && !u.At.Before(last.At) {
				last = u
			}
		}
	}
	return last.Model
}
