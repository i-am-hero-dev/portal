package sessionchannel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Answers in socket mode: the messages we write carry our own socket as
// `from`, so the session can answer with Claude Code's SendMessage. Claude
// Code then connects to that socket and writes one msgV:1 frame (no auth
// line: the socket's 0600 mode is the access check). We take the text and
// post it to the hub as the session's reply, the same thing reply_to_owner
// does over MCP.

// maxFrame caps one incoming line. It is far above what the hub stores: a long
// answer must be read whole to be cut (FitReply), not lost.
const maxFrame = 1 << 20

// wrapper is the <cross-session-message …> tag Claude Code puts around the
// text it sends; we store only the text inside.
var wrapper = regexp.MustCompile(`(?s)^\s*<cross-session-message[^>]*>\n?(.*?)\n?</cross-session-message>\s*$`)

// replyFrame is the part of an incoming frame we read.
type replyFrame struct {
	Type    string `json:"type"`
	From    string `json:"from"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// ReplyListener accepts the session's answers on our own socket.
type ReplyListener struct {
	// Path is our socket, e.g. /tmp/cc-socks/iamhero-<pid>.sock.
	Path string
	// Peer is the session's own socket: only frames from it are accepted.
	// Unused when Route is set.
	Peer string
	// Route, when set, serves many sessions on one socket (the runner): it
	// maps a frame's `from` and the pid of the process that really sent it
	// (from the socket, not from the frame) to the session id the answer is
	// stored for, or refuses it; PostTo then stores it. Post and Peer are
	// not used.
	Route func(from string, peerPID int) (sessionID string, ok bool)
	// PeerPID finds the pid behind a connection; nil means PeerPID, the
	// kernel's answer. Replaced in tests only.
	PeerPID func(net.Conn) (int, error)
	PostTo  func(ctx context.Context, sessionID, text string) error
	// Post sends one answer to the hub.
	Post func(ctx context.Context, text string) error
	Logf func(string, ...any)
	// Ready, when set, is closed once the socket listens with mode 0600:
	// only then may its address go into `from`.
	Ready chan<- struct{}
}

// listenPath is our socket, next to the session's (Claude Code picks a
// directory that is short enough for a unix socket path on this OS).
func listenPath(peer string) string {
	return filepath.Join(filepath.Dir(peer), "iamhero-"+strconv.Itoa(os.Getpid())+".sock")
}

// Run listens until ctx ends and removes the socket file on the way out.
func (l *ReplyListener) Run(ctx context.Context) error {
	// A file left by a crashed process with our pid would block the bind.
	if err := os.Remove(l.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove old socket: %w", err)
	}
	// Create the socket file for the owner only from the start (a later chmod would
	// leave a window with the umask's mode). The umask is the whole
	// process's: 0077 keeps a folder that another goroutine makes in this
	// moment usable.
	old := syscall.Umask(0o077)
	ln, err := net.Listen("unix", l.Path)
	syscall.Umask(old)
	if err != nil {
		return fmt.Errorf("listen %s: %w", l.Path, err)
	}
	// Close removes the file, once: a second removal could hit the socket of
	// whoever opened the path next.
	defer ln.Close() //nolint:errcheck // best effort on exit
	if err := os.Chmod(l.Path, 0o600); err != nil {
		return fmt.Errorf("chmod socket: %w", err)
	}
	if l.Ready != nil {
		close(l.Ready)
	}
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("accept: %w", err)
		}
		go l.serve(ctx, conn)
	}
}

// serve reads the frames of one connection.
func (l *ReplyListener) serve(ctx context.Context, conn net.Conn) {
	defer conn.Close() //nolint:errcheck // read side only
	// The sender's pid is read once, from the connection: a frame's `from`
	// is only a claim, any process that can open the 0600 socket (same
	// user) could write another session's path there.
	peerPID := 0
	if l.Route != nil {
		get := l.PeerPID
		if get == nil {
			get = PeerPID
		}
		pid, err := get(conn)
		if err != nil {
			l.Logf("iamhero-channel: reply refused: sender unknown: %v", err)
			return
		}
		peerPID = pid
	}
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return
	}
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 4096), maxFrame)
	for sc.Scan() {
		if err := l.handle(ctx, sc.Bytes(), peerPID); err != nil {
			l.Logf("iamhero-channel: %v", err)
		}
	}
	if err := sc.Err(); err != nil {
		l.Logf("iamhero-channel: reply connection: %v", err)
	}
}

// handle stores the answer one frame carries, if any.
func (l *ReplyListener) handle(ctx context.Context, line []byte, peerPID int) error {
	if l.Route == nil {
		text, err := l.parse(line)
		if err != nil {
			return fmt.Errorf("reply refused: %w", err)
		}
		if text == "" {
			return nil
		}
		if err := l.Post(ctx, text); err != nil {
			return fmt.Errorf("reply not stored: %w", err)
		}
		return nil
	}
	from, text, err := parseFrame(line)
	if err != nil || text == "" {
		return err
	}
	sid, ok := l.Route(from, peerPID)
	if !ok {
		return fmt.Errorf("reply refused: frame from %q, not from a session we serve", from)
	}
	if err := l.PostTo(ctx, sid, text); err != nil {
		return fmt.Errorf("reply not stored: %w", err)
	}
	return nil
}

// parse returns the answer text of one frame; "" for frames that carry
// none (an auth line). Frames from any other session are refused: only the
// session that started us answers through us.
func (l *ReplyListener) parse(line []byte) (string, error) {
	from, text, err := parseFrame(line)
	if err != nil || text == "" {
		return "", err
	}
	if from != "uds:"+l.Peer {
		return "", fmt.Errorf("frame from %q, not from this session", from)
	}
	return text, nil
}

// parseFrame returns the sender and answer text of one frame; empty text
// for frames that carry none (an auth line).
func parseFrame(line []byte) (from, text string, err error) {
	var f replyFrame
	if err := json.Unmarshal(bytes.TrimSpace(line), &f); err != nil {
		return "", "", fmt.Errorf("not a JSON frame")
	}
	if f.Type != "user" {
		return "", "", nil
	}
	var content string
	if err := json.Unmarshal(f.Message.Content, &content); err != nil {
		return "", "", fmt.Errorf("message content is not text")
	}
	if m := wrapper.FindStringSubmatch(content); m != nil {
		content = m[1]
	}
	return f.From, strings.TrimSpace(content), nil
}

// postReply sends an answer to the hub for the session the channel follows.
func postReply(client *http.Client, baseURL, token string, session func() string) func(context.Context, string) error {
	return func(ctx context.Context, text string) error {
		body, err := json.Marshal(map[string]string{"session_id": session(), "text": FitReply(text)})
		if err != nil {
			return fmt.Errorf("encode reply: %w", err)
		}
		ctx, cancel := context.WithTimeout(ctx, requestLimit)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/v1/agent-messages/reply", bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("build reply request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("post reply: %w", err)
		}
		defer resp.Body.Close() //nolint:errcheck // status is what matters
		if resp.StatusCode != http.StatusCreated {
			return fmt.Errorf("post reply: status %d", resp.StatusCode)
		}
		return nil
	}
}
