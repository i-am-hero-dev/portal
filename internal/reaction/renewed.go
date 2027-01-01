package reaction

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// A replaced review that counts again is renewed: a new request on the same record. The
// workflow carries the number it was launched for, and a step of an older one does nothing,
// however late its retry comes.

type renewalKey struct{}

// ForRenewal says for which renewal of the record the caller works.
func ForRenewal(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, renewalKey{}, n)
}

// renewalOf is that number; ok is false for a caller that is no workflow step.
func renewalOf(ctx context.Context) (n int, ok bool) {
	n, ok = ctx.Value(renewalKey{}).(int)
	return n, ok
}

// renewedError: the record was renewed since the caller was started. r is what it is now.
type renewedError struct{ r *Record }

func (e *renewedError) Error() string { return "the review was asked for anew" }

// asLaunched reads the record for a step, and fails when it is not the request of the step.
func asLaunched(ctx context.Context, records Records, id bson.ObjectID) (*Record, error) {
	r, err := records.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if n, ok := renewalOf(ctx); ok && r.Renewals != n {
		return nil, &renewedError{r: r}
	}
	return r, nil
}

// asStep turns a renewal that a step met into its result.
func asStep(s Step, err error) (Step, error) {
	var renewed *renewedError
	if errors.As(err, &renewed) {
		return Step{Outcome: Renewed, Renewals: renewed.r.Renewals}, nil
	}
	return s, err
}

// stopPutAside, on a renewal that a step met, stops what the reviewers of before may have
// started: a stop that came before the run existed found nothing. A repeat is harmless.
func stopPutAside(ctx context.Context, err error, stop func(*Record, *Attempt) error) error {
	var renewed *renewedError
	if !errors.As(err, &renewed) {
		return err
	}
	for i := range renewed.r.Earlier {
		if serr := stop(renewed.r, &renewed.r.Earlier[i]); serr != nil {
			return fmt.Errorf("stop a reviewer of before: %w", serr) // tried again
		}
	}
	return err
}

// stopRun ends the run of an attempt that was put aside and frees its place.
func (v *Reviewer) stopRun(ctx context.Context) func(*Record, *Attempt) error {
	return func(r *Record, a *Attempt) error {
		if err := v.Runs.Stop(ctx, r.TenantID, a.RunID, replacedBy); err != nil {
			return err
		}
		return v.Seats.Leave(ctx, r, a)
	}
}

// dropRequest is stopRun for a Codex session.
func (c *Codex) dropRequest(ctx context.Context) func(*Record, *Attempt) error {
	return func(r *Record, a *Attempt) error {
		if err := c.Sessions.Drop(ctx, r, a); err != nil {
			return err
		}
		return c.Seats.Leave(ctx, r, a)
	}
}

const fieldRenewals = "renewals"

// sameRenewal is the part of a write's filter that refuses an older step. A record from
// before the count has none: that is 0.
func sameRenewal(ctx context.Context) bson.D {
	n, ok := renewalOf(ctx)
	switch {
	case !ok:
		return nil
	case n == 0:
		return bson.D{{Key: fieldRenewals, Value: bson.D{{Key: "$in", Value: bson.A{0, nil}}}}}
	}
	return bson.D{{Key: fieldRenewals, Value: n}}
}
