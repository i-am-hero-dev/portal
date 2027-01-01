package sessionrelay

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"iamhero.dev/internal/sessionchannel"
	"iamhero.dev/pkg/utc"
)

// defaultLeaseSafe stays well under the hub's 60 s lease.
const defaultLeaseSafe = 45 * time.Second

// deliverAll writes the leased messages and settles each one right after
// its own write. Claude sessions, Codex threads and Pi sessions run in
// separate goroutines, so a slow adapter delays only its own messages: a
// message already written must not wait for another adapter's turn before
// its result reaches the hub, or its lease could run out and the hub would
// hand it out a second time.
func (r *Relay) deliverAll(ctx context.Context, leasedAt time.Time, msgs []Leased, byID map[string]Session, piByID map[string]PiSession, from string) error {
	var claude, codex, pi []Leased
	for _, m := range msgs {
		switch {
		case strings.HasPrefix(m.SessionID, CodexPrefix) && r.Codex != nil:
			codex = append(codex, m)
		case strings.HasPrefix(m.SessionID, PiPrefix) && r.Pi != nil:
			pi = append(pi, m)
		default:
			claude = append(claude, m)
		}
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	run := func(list []Leased, deliver func(Leased) string) {
		if len(list) == 0 {
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, m := range list {
				outcome := r.guarded(leasedAt, m, deliver)
				if err := r.settle(ctx, []Result{{ID: m.ID, Outcome: outcome}}); err != nil {
					mu.Lock()
					errs = append(errs, err)
					mu.Unlock()
				}
			}
		}()
	}
	run(claude, func(m Leased) string { return r.deliver(byID, m, from) })
	run(codex, func(m Leased) string {
		// The lease's end travels with the message into every RPC before
		// the write (see CodexLink.deliver).
		dctx, cancel := context.WithDeadline(ctx, leasedAt.Add(r.leaseSafe()))
		defer cancel()
		return r.Codex.deliver(dctx, r, m)
	})
	run(pi, func(m Leased) string { return r.Pi.deliver(ctx, r, piByID, m) })
	wg.Wait()
	return errors.Join(errs...)
}

// leaseSafe is how long after the lease a message may still be written.
func (r *Relay) leaseSafe() time.Duration {
	if r.LeaseSafe <= 0 {
		return defaultLeaseSafe
	}
	return r.LeaseSafe
}

// guarded refuses to write once the lease is too old: the hub may already
// have given the message to someone else. Nothing is sent then, so it is
// reported failed (a no-op at the hub if the lease is already gone).
func (r *Relay) guarded(leasedAt time.Time, m Leased, deliver func(Leased) string) string {
	if outcome, ok := r.writtenAs(m.ID); ok {
		return outcome
	}
	if utc.Now().Sub(leasedAt) > r.leaseSafe() {
		r.Logf("session relay: lease of %s is too old to write, message back to the queue", m.ID)
		return Failed
	}
	outcome := deliver(m)
	if outcome == Failed {
		r.forgetWritten([]string{m.ID}) // it surely did not arrive
	} else {
		r.noteWritten(m.ID, outcome)
	}
	return outcome
}

// deliver writes one message and names the outcome: nothing sent → failed
// (back to the queue), written → delivered, anything in between →
// uncertain (never retried blindly: a command could run twice).
func (r *Relay) deliver(byID map[string]Session, m Leased, from string) string {
	s, ok := byID[m.SessionID]
	if !ok {
		return Failed
	}
	// The scan is a few polls old and the lease call took a network round
	// trip: /clear or a resume may have given the same process and socket
	// another session id since. Read the file again right before writing;
	// a changed conversation means the message is not for it.
	cur, live := readSession(r.Dir, fmt.Sprintf("%d.json", s.PID), s.PID, r.Alive)
	if !live || cur.ID != s.ID || cur.Target.Path != s.Target.Path {
		r.Logf("session relay: %s changed since the scan, message back to the queue", s.ID)
		return Failed
	}
	t := cur.Target
	t.From = from
	r.noteWritten(m.ID, Uncertain)
	err := r.Push(t, m.Text+"\n\n("+MarkerPrefix+m.ID+")")
	switch {
	case err == nil:
		r.noteDelivery(cur, m.ID, m.FromSession)
		return Delivered
	case errors.Is(err, sessionchannel.ErrNotSent):
		r.Logf("session relay: %s not reachable, message back to the queue: %v", s.ID, err)
		return Failed
	default:
		r.noteDelivery(cur, m.ID, m.FromSession)
		r.Logf("session relay: %s write broke off, message marked uncertain: %v", s.ID, err)
		return Uncertain
	}
}

// settle reports the outcomes, with a retry: a delivered message whose
// result is lost would be handed out again when its lease runs out.
func (r *Relay) settle(ctx context.Context, results []Result) error {
	var err error
	for _, wait := range []time.Duration{0, time.Second, 3 * time.Second} {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		var recorded []string
		if recorded, err = r.Hub.Settle(ctx, r.RunnerID, results); err == nil {
			r.forgetWritten(recorded)
			return nil
		}
	}
	return fmt.Errorf("settle %d results: %w", len(results), err)
}
