package sessionrelay

import (
	"context"
	"errors"
	"net/http"
	"time"

	"iamhero.dev/internal/sessionchannel"
	"iamhero.dev/pkg/utc"
)

// outboxEvery is how often unsent answers are posted again.
const outboxEvery = 15 * time.Second

// box returns the outbox, loading the file on first use (so a relay that
// restarted picks up what the last one left).
func (r *Relay) box() *outbox {
	r.boxOnce.Do(func() { r.outbox = loadOutbox(r.OutboxPath) })
	return r.outbox
}

// sendReply is how every final answer reaches the hub: it is written to the
// outbox first, then posted; the entry is removed only after the hub took
// it. A failed post is not an error for the caller, the answer is kept and
// the retry loop (flushOutbox) posts it again.
func (r *Relay) sendReply(ctx context.Context, sessionID, text, inReplyTo string) error {
	text = sessionchannel.FitReply(text) // before the outbox: its reader takes lines of up to 1 MB
	e := outboxEntry{ReplyID: replyIDFor(sessionID, inReplyTo), SessionID: sessionID, InReplyTo: inReplyTo, Text: text, Created: utc.Now()}
	box := r.box()
	if err := box.add(e); err != nil {
		// Not saved: still try once, as before the outbox existed.
		r.Logf("session relay: reply not saved for retry: %v", err)
		return r.Hub.PostReply(ctx, sessionID, text, inReplyTo, e.ReplyID)
	}
	if !box.begin(e.ReplyID) {
		return nil // already being posted
	}
	defer box.end(e.ReplyID)
	if err := r.post(ctx, box, e); err != nil {
		r.Logf("session relay: reply to %s kept for retry: %v", sessionID, err)
	}
	return nil
}

// post sends one entry and removes it when the hub took it or refused it
// for good (a 4xx other than 408/429 will not change on its own).
func (r *Relay) post(ctx context.Context, box *outbox, e outboxEntry) error {
	err := r.Hub.PostReply(ctx, e.SessionID, e.Text, e.InReplyTo, e.ReplyID)
	var se *statusError
	if err != nil && errors.As(err, &se) && se.Code >= 400 && se.Code < 500 && se.Code != http.StatusRequestTimeout && se.Code != http.StatusTooManyRequests {
		r.Logf("session relay: hub refused reply %s (%d), dropped", e.ReplyID, se.Code)
		err = nil
	}
	if err != nil {
		return err
	}
	if rerr := box.remove(e.ReplyID); rerr != nil {
		r.Logf("session relay: outbox: %v", rerr)
	}
	return nil
}

// flushOutbox posts the waiting answers again, oldest first. It stops when the
// hub does not answer (the rest would only wait for their timeouts); an answer
// that the hub fails to take does not hold up the ones behind it. Answers older
// than outboxGiveUp are dropped.
func (r *Relay) flushOutbox(ctx context.Context) {
	box := r.box()
	for _, e := range box.snapshot() {
		if ctx.Err() != nil {
			return
		}
		if utc.Now().Sub(e.Created) > outboxGiveUp {
			r.Logf("session relay: reply %s to %s is older than %s, dropped", e.ReplyID, e.SessionID, outboxGiveUp)
			if err := box.remove(e.ReplyID); err != nil {
				r.Logf("session relay: outbox: %v", err)
			}
			continue
		}
		if !box.begin(e.ReplyID) {
			continue
		}
		err := r.post(ctx, box, e)
		box.end(e.ReplyID)
		if err != nil {
			r.Logf("session relay: reply %s still not delivered: %v", e.ReplyID, err)
			var se *statusError
			if !errors.As(err, &se) {
				return
			}
		}
	}
}

// runOutbox retries unsent answers until ctx ends.
func (r *Relay) runOutbox(ctx context.Context) {
	every := r.OutboxEvery
	if every == 0 {
		every = outboxEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		r.flushOutbox(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
