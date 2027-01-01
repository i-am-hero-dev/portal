package temporal

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/runner"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// SessionStarter starts a session for a message that found none (the run
// service's ScheduledStart).
type SessionStarter interface {
	// Started reports whether message id has its run already, and where.
	Started(ctx context.Context, tenantID string, id bson.ObjectID) (machine string, ok bool, err error)
	// Start queues the run. A refusal is an errx error with the reason.
	Start(ctx context.Context, t *taskmodel.Task, in *runner.ScheduledStartInput) (machine string, err error)
}

// WithStarter lets messages that ask for it start a session when none is
// live. Without it they are skipped like the others.
func (a *Activities) WithStarter(s SessionStarter) *Activities {
	a.starter = s
	return a
}

// alreadyStarted ends a retry of a delivery that started its session but did
// not get to record it. Without this the new session would be found live and
// get the same text a second time.
func (a *Activities) alreadyStarted(ctx context.Context, r *model.Reminder, now time.Time) (bool, error) {
	if !r.StartIfNone || a.starter == nil {
		return false, nil
	}
	machine, ok, err := a.starter.Started(ctx, r.TenantID, r.ID)
	if err != nil {
		return false, fmt.Errorf("look for the message's run: %w", err)
	}
	if !ok {
		return false, nil
	}
	return true, a.finish(ctx, r, now, model.StatusStarted+machine)
}

// noSession ends a delivery that found no live session: it starts one when
// the message asks for that, else the message is skipped. detail says how
// the session was looked for.
func (a *Activities) noSession(ctx context.Context, r *model.Reminder, t *taskmodel.Task, now time.Time, detail string) error {
	if !r.StartIfNone || a.starter == nil {
		return a.finish(ctx, r, now, model.StatusSkippedNoSession+" ("+detail+")")
	}
	machine, err := a.starter.Start(ctx, t, &runner.ScheduledStartInput{
		ID: r.ID, Machine: r.Machine, Folder: r.Cwd, Prompt: sessionText(t, r.Message), Person: r.StartBy,
	})
	var dom *errx.Error
	if errors.As(err, &dom) && dom.Kind() != errx.KindInternal {
		// Another delivery of this message may have started it meanwhile and,
		// with that, be the reason for the refusal (the last start of the day).
		if done, serr := a.alreadyStarted(ctx, r, now); done || serr != nil {
			return serr
		}
		return a.finish(ctx, r, now, model.StatusSkippedNoSession+", none started: "+dom.Error())
	}
	if err != nil {
		return fmt.Errorf("start a session for the message: %w", err)
	}
	logctx.L(ctx, a.log).Info("session started for a message", zap.String("reminderID", r.ID.Hex()), zap.String("task", t.Key), zap.String("machine", machine))
	return a.finish(ctx, r, now, model.StatusStarted+machine)
}

// triedDetail lists the steps of the lookup.
func triedDetail(tried []string) string { return "tried: " + strings.Join(tried, ", ") }
