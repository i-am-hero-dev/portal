package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	pushservice "iamhero.dev/internal/push/service"
	"iamhero.dev/pkg/logctx"
)

// notifyPending pushes each pending episode until one device has taken it. The
// push claim is taken first, so two runs never both push. Then, right before
// the deliver and for every attempt, retries included, the episode is checked
// against the current state; one that no longer qualifies is closed with the
// reason and not pushed. A push that errored or reached no device (none
// registered, all failed) drops the claim and sets a backoff (doubling from a
// minute, capped at an hour), so episodes that keep failing do not fill every
// sweep and starve newer ones.
// A run that died after taking the claim leaves "sending" with a timestamp;
// after NotifyLease the next run takes it over. Right before the push leaves
// the claim becomes "delivering", which nobody takes over: the owner is told
// of an episode once, even when the run dies, or the result cannot be stored,
// after the push went out. The price is that a run that dies between that mark
// and the push leaves the episode untold; it stays on the Sessions page.
// Once at least one device took the push, or may have taken it (the push
// service got the request and never answered), it is not pushed again.
func (w *Watchdog) notifyPending(ctx context.Context, now time.Time) (int, error) {
	if !w.cfg.Push.Enabled() {
		return 0, nil // the episode stays on the Sessions page; nothing is lost
	}
	// Only episodes that need a push, oldest first: ones already sent never
	// take a place in the limit.
	open, err := w.cfg.Stalls.PendingStalls(ctx, now, model.NotifyLease, maxOpen)
	if err != nil {
		return 0, fmt.Errorf("list pending stalls: %w", err)
	}
	var checkErr error
	sent := 0
	for i := range open {
		st := &open[i]
		token, ok, err := w.cfg.Stalls.ClaimNotify(ctx, st.ID, now, model.NotifyLease)
		if err != nil {
			return sent, err
		}
		if !ok {
			continue
		}
		// The check that counts runs after the claim and right before the
		// deliver: whatever changed while the claim was taken (the task went to
		// another session, the owner was asked) is seen here, and no push goes
		// out about the old holder.
		reasons, err := w.recheck(ctx, []model.Stall{*st}, now)
		if err != nil {
			// Back off failed checks so a full page of unavailable hosted
			// sessions cannot starve an unrelated notification on the next sweep.
			retryErr := w.cfg.Stalls.RetryNotify(ctx, st.ID, token, now.Add(model.RetryBase))
			checkErr = errors.Join(checkErr, err, retryErr)
			continue
		}
		if why, gone := reasons[st.ID]; gone {
			if why == whyPaused {
				if retryErr := w.cfg.Stalls.RetryNotify(ctx, st.ID, token, now.Add(model.RetryBase)); retryErr != nil {
					return sent, retryErr
				}
				continue
			}
			if cerr := w.cfg.Stalls.CloseStall(ctx, st.ID, now, why); cerr != nil {
				w.dropClaim(ctx, st, token)
				return sent, cerr
			}
			w.dropClaim(ctx, st, token)
			continue
		}
		told, err := w.deliver(ctx, st, token, now)
		if err != nil {
			checkErr = errors.Join(checkErr, err)
		}
		if told {
			sent++
		}
	}
	return sent, checkErr
}

// settleTimeout bounds storing the outcome of a push.
const settleTimeout = 5 * time.Second

// deliver pushes a claimed episode and stores the outcome; told says whether a
// device took it or may have.
func (w *Watchdog) deliver(ctx context.Context, st *model.Stall, token bson.ObjectID, now time.Time) (told bool, err error) {
	log := logctx.L(ctx, w.cfg.Log)
	owned, err := w.cfg.Stalls.BeginDelivery(ctx, st.ID, token)
	if err != nil {
		// The write may still have been applied, so the claim is given back.
		return false, errors.Join(err, w.retry(ctx, st, token, now.Add(model.RetryBase)))
	}
	if !owned {
		log.Warn("stall push not started: the claim was taken over or the episode closed", zap.String("task", st.TaskKey))
		w.dropClaim(ctx, st, token)
		return false, nil
	}
	res, err := w.push(ctx, st)
	if err != nil || res.Sent+res.Unknown == 0 {
		delay := model.RetryDelay(st.Attempts + 1)
		log.Warn("stall push not delivered, will retry", zap.String("task", st.TaskKey),
			zap.Int("failed", res.Failed), zap.Int("gone", res.Gone), zap.Duration("retry_in", delay), zap.Error(err))
		if rerr := w.retry(ctx, st, token, now.Add(delay)); rerr != nil {
			log.Warn("stall push back-off failed", zap.Error(rerr))
		}
		return false, nil
	}
	settle, cancel := settleContext(ctx)
	defer cancel()
	if _, err := w.cfg.Stalls.MarkNotified(settle, st.ID, token); err != nil {
		// Still "delivering", which is never pushed again either.
		log.Warn("stall push mark failed", zap.Error(err))
	}
	return true, nil
}

// settleContext outlives a run cancelled during the push, so that its outcome
// is still stored.
func settleContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
}

// retry gives the claim back and backs the episode off until next.
func (w *Watchdog) retry(ctx context.Context, st *model.Stall, token bson.ObjectID, next time.Time) error {
	settle, cancel := settleContext(ctx)
	defer cancel()
	return w.cfg.Stalls.RetryNotify(settle, st.ID, token, next)
}

// dropClaim gives the lease back without counting an attempt.
func (w *Watchdog) dropClaim(ctx context.Context, st *model.Stall, token bson.ObjectID) {
	if err := w.cfg.Stalls.ReleaseNotify(ctx, st.ID, token); err != nil {
		logctx.L(ctx, w.cfg.Log).Warn("stall push release failed", zap.Error(err))
	}
}

func (w *Watchdog) push(ctx context.Context, st *model.Stall) (pushservice.Result, error) {
	owner := st.OwnerID
	if owner == "" {
		var err error
		if owner, err = w.cfg.Owners.OwnerOf(ctx, st.TenantID); err != nil {
			return pushservice.Result{}, fmt.Errorf("find owner: %w", err)
		}
	}
	if st.Recovery != "" {
		return w.cfg.Push.DeliverToUser(ctx, owner, pushservice.Payload{Title: "A session needs you", Body: st.TaskKey + ": " + st.Recovery, URL: "/runner-sessions/" + st.RunID.Hex(), Tag: "stall-" + st.ID.Hex()})
	}
	if !st.RunID.IsZero() {
		return w.cfg.Push.DeliverToUser(ctx, owner, pushservice.Payload{Title: "A session is stuck", Body: fmt.Sprintf("%s: no model output or tool progress.", st.TaskKey), URL: "/runner-sessions/" + st.RunID.Hex(), Tag: "stall-" + st.ID.Hex()})
	}
	return w.cfg.Push.DeliverToUser(ctx, owner, pushservice.Payload{
		Title: "A session is probably stuck (estimated)",
		Body:  fmt.Sprintf("%s: no hook events for %d min while it holds the task. It may also be thinking or waiting.", st.TaskKey, int(st.SilentFor.Minutes())),
		URL:   "/sessions",
		Tag:   "stall-" + st.ID.Hex(),
	})
}
