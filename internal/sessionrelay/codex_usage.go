package sessionrelay

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"iamhero.dev/internal/codexrollout"
)

const (
	// usageEvery is how often the usage of the served threads is read.
	usageEvery = time.Minute
	// maxUsageEntries is the hub's cap for one session; the newest are sent.
	maxUsageEntries = 10000
)

// codexUsage sends the token usage of the served Codex threads to the hub:
// Codex has no hook that could, so it is read from Codex's own files. Every
// upload holds the whole session and replaces the earlier one, so sending
// again never counts twice.
type codexUsage struct {
	mu      sync.Mutex
	running bool
	next    time.Time
	reader  codexrollout.Reader
	threads map[string]*followed // thread id
}

// followed is a thread whose usage is kept up to date.
type followed struct {
	thread CodexThread
	open   bool
	sent   int // requests in the last upload
}

// newCodexUsage reads the rollouts under home.
func newCodexUsage(home string) *codexUsage {
	return &codexUsage{reader: codexrollout.Reader{Files: codexrollout.Files{Dir: filepath.Join(home, ".codex", "sessions")}}}
}

// follow takes the threads served now and starts a round when one is due. It
// never waits for it: messages must not wait for files or uploads.
func (u *codexUsage) follow(ctx context.Context, r *Relay, ts []CodexThread, now time.Time) {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.running || now.Before(u.next) {
		return
	}
	if u.threads == nil {
		u.threads = map[string]*followed{}
	}
	for _, f := range u.threads {
		f.open = false
	}
	for _, t := range ts {
		f := u.threads[t.ID]
		if f == nil {
			f = &followed{}
			u.threads[t.ID] = f
		}
		f.thread, f.open = t, true
	}
	if len(u.threads) == 0 {
		return
	}
	u.running, u.next = true, now.Add(usageEvery)
	go func() {
		u.round(ctx, r)
		u.mu.Lock()
		u.running = false
		u.mu.Unlock()
	}()
}

// round sends the sessions that made requests since their last upload. A
// thread that was closed gets this one more round, for its last requests,
// and is dropped once they are sent. Only one round runs at a time, and
// follow leaves threads alone meanwhile.
func (u *codexUsage) round(ctx context.Context, r *Relay) {
	ids := make([]string, 0, len(u.threads))
	for id := range u.threads {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	all, err := u.reader.Read(ids)
	if err != nil {
		r.Logf("session relay: codex usage: %v", err)
		return
	}
	for _, id := range ids {
		f := u.threads[id]
		if n := len(all[id]); n != f.sent {
			if err := r.Hub.CodexUsage(ctx, &f.thread, all[id]); err != nil {
				r.Logf("session relay: usage of codex thread %s not stored: %v", id, err)
				if !refusedForGood(err) {
					continue
				}
			}
			f.sent = n
		}
		if !f.open {
			delete(u.threads, id)
		}
	}
}

// refusedForGood tells a refusal the same upload would meet again.
func refusedForGood(err error) bool {
	var st *statusError
	return errors.As(err, &st) && st.Code >= 400 && st.Code < 500 &&
		st.Code != http.StatusRequestTimeout && st.Code != http.StatusTooManyRequests && st.Code != http.StatusUnauthorized
}

// CodexUsage uploads the requests of a Codex session as a transcript that has
// usage and no turns: the conversation never leaves the machine.
func (h *Hub) CodexUsage(ctx context.Context, t *CodexThread, usage []codexrollout.Entry) error {
	dropped := max(len(usage)-maxUsageEntries, 0)
	return h.post(ctx, "/api/v1/agent-sessions/transcript", codexUsageBody{
		SessionID: t.SessionID, UsageOnly: true, Cwd: t.Cwd, Remote: t.Remote, Branch: t.Branch,
		Usage: usage[dropped:], Dropped: dropped,
	}, http.StatusAccepted, nil)
}

// codexUsageBody is the upload. The id and the mark come first: the hub
// reads no further before it answers.
type codexUsageBody struct {
	SessionID string               `json:"session_id"`
	UsageOnly bool                 `json:"usage_only"`
	Cwd       string               `json:"cwd,omitempty"`
	Remote    string               `json:"git_remote,omitempty"`
	Branch    string               `json:"git_branch,omitempty"`
	Usage     []codexrollout.Entry `json:"usage"`
	Dropped   int                  `json:"usage_dropped"`
}
