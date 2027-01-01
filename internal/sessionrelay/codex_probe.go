package sessionrelay

import (
	"context"
	"time"

	"iamhero.dev/pkg/utc"
)

// probeWait bounds one probe, so a daemon that hangs cannot stall the poll.
const probeWait = 10 * time.Second

// probeStuck starts a background round that tries to resume each stuck
// thread whose pause is over (see resumeBackoff.due). It never blocks the
// poll: a daemon that hangs on a dead thread would otherwise hold back the
// delivery to every healthy session. One round at a time; a thread that
// answers is cleared and leased again on the next poll, one that does
// not starts its next, longer pause.
func (l *CodexLink) probeStuck(ctx context.Context, r *Relay, ts []CodexThread, now time.Time) {
	due := l.backoff.due(ts, now)
	if len(due) == 0 || !l.probing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer l.probing.Store(false)
		l.probeRound(ctx, r, due)
	}()
}

func (l *CodexLink) probeRound(ctx context.Context, r *Relay, due []string) {
	for _, sid := range due {
		if err := l.probe(ctx, sid[len(CodexPrefix):]); err != nil {
			pause := l.backoff.failed(sid, utc.Now(), err)
			r.Logf("session relay: codex thread %s still not open, next try in %s: %v", sid, pause, err)
			continue
		}
		l.backoff.resumed(sid)
		r.Logf("session relay: codex thread %s answers again", sid)
	}
}

// probe resumes a thread on its own connection and lets go of it at once;
// nothing is written into the thread.
func (l *CodexLink) probe(ctx context.Context, threadID string) error {
	ctx, cancel := context.WithTimeout(ctx, probeWait)
	defer cancel()
	c, err := dialCodex(ctx, l.Sock)
	if err != nil {
		return err
	}
	defer c.Close()
	if err = c.Call(ctx, "thread/resume", resumeParams(threadID), nil); err != nil {
		return err
	}
	return c.Call(ctx, "thread/unsubscribe", map[string]any{keyThreadID: threadID}, nil)
}

// resumeParams rejoins a thread without its history: by default the answer
// holds every turn of the conversation, and a session of a few days is larger
// than codexReadLimit, so it could never be opened.
func resumeParams(threadID string) map[string]any {
	return map[string]any{keyThreadID: threadID, "excludeTurns": true}
}

// keyThreadID is the parameter name of the daemon's thread RPCs.
const keyThreadID = "threadId"
