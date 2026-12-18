package sessionrelay

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"

	"iamhero.dev/pkg/utc"
)

// PiLink serves Pi sessions that run the iamhero extension. Installing the
// extension is not enough: a session is announced and leased only when its
// folder is on the allowlist (`iamhero pi allow`), so the owner picks the
// projects Hero may talk to. An empty allowlist serves none.
type PiLink struct {
	Dir     string // ~/.config/iamhero/pi
	ann     announcer
	mu      sync.Mutex
	replied map[string]bool // message ids whose answer is stored already
}

// allowFile is the folder allowlist next to the extension's folder.
func (l *PiLink) allowFile() string { return filepath.Join(filepath.Dir(l.Dir), PiAllowName) }

// sessions lists the live, allowed Pi sessions and announces them to the hub.
func (l *PiLink) sessions(ctx context.Context, hub *Hub, alive func(int) bool) []PiSession {
	allow := LoadPiAllow(l.allowFile())
	var ss []PiSession
	for _, s := range DiscoverPi(l.Dir, alive) {
		if PiAllowed(allow, s.Cwd) {
			ss = append(ss, s)
		}
	}
	open := make([]openSession, 0, len(ss))
	for _, s := range ss {
		open = append(open, openSession{ID: s.SessionID, Active: s.Busy, Cwd: s.Cwd, Name: "Pi · " + filepath.Base(s.Cwd)})
	}
	l.ann.announce(ctx, hub, open, utc.Now())
	return ss
}

// deliver hands one message to its Pi session. Outcomes as for Claude:
// nothing reached Pi → failed (back to the queue), Pi confirmed → delivered
// (and read: Pi took the text into a turn), anything else → uncertain. The
// final answer of the run comes back on the same connection.
func (l *PiLink) deliver(ctx context.Context, r *Relay, byID map[string]PiSession, m Leased) string {
	s, ok := byID[m.SessionID]
	if !ok {
		return Failed
	}
	// The marker the extension binds the answer by must be the only one in
	// the text: a "(hero-msg:" typed or quoted by the sender is defused.
	text := strings.ReplaceAll(m.Text, "("+MarkerPrefix, "( "+MarkerPrefix)
	conn, rd, err := piPush(s.Sock, m.ID, strings.TrimPrefix(s.SessionID, PiPrefix), text+"\n\n("+MarkerPrefix+m.ID+")", piMode(m.Steer))
	switch {
	case err == nil:
	case errors.Is(err, errNotSent):
		r.Logf("session relay: pi %s not reachable, message back to the queue: %v", m.SessionID, err)
		return Failed
	default:
		r.Logf("session relay: pi %s write broke off, message marked uncertain: %v", m.SessionID, err)
		return Uncertain
	}
	if err := r.Hub.Seen(ctx, m.SessionID, []string{m.ID}); err != nil {
		r.Logf("session relay: pi read mark: %v", err)
	}
	go l.answer(context.WithoutCancel(ctx), r, conn, rd, m.SessionID, m.ID)
	return Delivered
}

// piMode picks how a busy Pi takes the text: queued as a follow-up after
// its current run (the default, nothing is interrupted), or steered into
// the run when the hub flagged the message (the sender wrote "!steer ").
func piMode(steer bool) string {
	if steer {
		return "steer"
	}
	return "followUp"
}

// answer waits for the answer to this very request and stores it as the
// reply. The frame must name this message id and this Pi session, and an id
// is stored once, so a second sender or a repeated frame cannot put another
// conversation's text here.
func (l *PiLink) answer(ctx context.Context, r *Relay, conn net.Conn, rd *bufio.Reader, sid, msgID string) {
	defer conn.Close() //nolint:errcheck // read side only
	if err := conn.SetDeadline(utc.Now().Add(answerWait)); err != nil {
		return
	}
	line, err := rd.ReadBytes('\n')
	if err != nil {
		return // the session ended or settled without an answer
	}
	var in struct {
		ID        string `json:"id"`
		SessionID string `json:"sessionId"`
		Reply     string `json:"reply"`
	}
	if json.Unmarshal(line, &in) != nil || in.Reply == "" {
		return
	}
	if in.ID != msgID || PiPrefix+in.SessionID != sid {
		r.Logf("session relay: pi answer for another request ignored (%s)", msgID)
		return
	}
	l.mu.Lock()
	if l.replied == nil {
		l.replied = map[string]bool{}
	}
	dup := l.replied[msgID]
	l.replied[msgID] = true
	l.mu.Unlock()
	if dup {
		return
	}
	if err := r.sendReply(ctx, sid, in.Reply, msgID); err != nil {
		r.Logf("session relay: pi reply not stored: %v", err)
	}
}
