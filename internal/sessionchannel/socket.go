package sessionchannel

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Socket delivery: when an organisation's managed settings switch channels
// off, Claude Code drops channel events. Every session also listens on a
// local messaging socket (the one Claude Code sessions use to message each
// other), and a message written there shows up in the conversation as a
// <cross-session-message>. The protocol is not documented, so we check the
// session's advertised protocol version before every poll and stay silent
// on anything we do not know.

// supportedPeerProtocol is the only messaging protocol version we speak.
const supportedPeerProtocol = 1

// noReplyFrom is the sender address when we could not open our own socket:
// nothing listens there, and the body says so.
const noReplyFrom = "uds:/tmp/cc-socks/iamhero.sock"

// socketDialLimit bounds one delivery so a stuck socket cannot hang the poller.
const socketDialLimit = 5 * time.Second

// SocketTarget is the session's messaging socket and the token it accepts.
type SocketTarget struct {
	Path  string // e.g. /tmp/cc-socks/<pid>.sock
	Token string // CLAUDE_CODE_MESSAGING_TOKEN or the session's peerToken
	// SessionFile is ~/.claude/sessions/<pid>.json of the claude process
	// that started us; its peerProtocol gates every delivery.
	SessionFile string
	// From is our own socket (uds:…) where the session's SendMessage
	// answers arrive; empty means we are not listening.
	From string
}

// sessionInfo is the part of ~/.claude/sessions/<pid>.json we read.
type sessionInfo struct {
	PeerProtocol        int    `json:"peerProtocol"`
	MessagingSocketPath string `json:"messagingSocketPath"`
}

// loadSocketTarget finds the parent session's socket: the env Claude Code
// passes to MCP servers first, the session files as a fallback for older
// versions that do not pass them.
func loadSocketTarget(getenv func(string) string, home string, ppid int) (SocketTarget, error) {
	dir := filepath.Join(home, ".claude", "sessions")
	t := SocketTarget{
		Path:        strings.TrimSpace(getenv("CLAUDE_CODE_MESSAGING_SOCKET")),
		Token:       strings.TrimSpace(getenv("CLAUDE_CODE_MESSAGING_TOKEN")),
		SessionFile: filepath.Join(dir, strconv.Itoa(ppid)+".json"),
	}
	if t.Path == "" {
		info, err := readSessionInfo(t.SessionFile)
		if err != nil {
			return t, err
		}
		t.Path = info.MessagingSocketPath
	}
	if t.Token == "" && t.Path != "" {
		sum := sha256.Sum256([]byte(t.Path))
		t.Token = readPeerToken(filepath.Join(dir, fmt.Sprintf("%d.%s.key", ppid, hex.EncodeToString(sum[:]))))
	}
	switch {
	case t.Path == "":
		return t, fmt.Errorf("no messaging socket: CLAUDE_CODE_MESSAGING_SOCKET is not set and %s has none", t.SessionFile)
	case !tokenFormat.MatchString(t.Token):
		return t, fmt.Errorf("no messaging token: CLAUDE_CODE_MESSAGING_TOKEN is not set and no session key file")
	}
	return t, nil
}

func readSessionInfo(path string) (sessionInfo, error) {
	var info sessionInfo
	b, err := os.ReadFile(path) //nolint:gosec // path built from our parent pid under ~/.claude
	if err != nil {
		return info, fmt.Errorf("read session file: %w", err)
	}
	if err := json.Unmarshal(b, &info); err != nil {
		return info, fmt.Errorf("parse session file %s: %w", path, err)
	}
	return info, nil
}

// readPeerToken returns the peerToken of a session key file, "" if absent.
func readPeerToken(path string) string {
	b, err := os.ReadFile(path) //nolint:gosec // path built from our parent pid under ~/.claude
	if err != nil {
		return ""
	}
	var k struct {
		PeerToken string `json:"peerToken"`
	}
	if json.Unmarshal(b, &k) != nil {
		return ""
	}
	return strings.TrimSpace(k.PeerToken)
}

// Check says whether the session still speaks the protocol we know. It is
// run before every poll, so a message stays queued on the hub instead of
// being taken off the queue and lost.
func (t SocketTarget) Check() error {
	info, err := readSessionInfo(t.SessionFile)
	if err != nil {
		return err
	}
	if info.PeerProtocol != supportedPeerProtocol {
		return fmt.Errorf("session speaks messaging protocol %d, iamhero only %d: not delivering", info.PeerProtocol, supportedPeerProtocol)
	}
	return nil
}

// ErrNotSent marks a Push that failed before any byte reached the
// session (no socket, connection refused): the message can safely go back
// to the queue. Any other Push error may have delivered part or all of it.
var ErrNotSent = errors.New("not sent")

// Push writes one message into the session's socket: an auth line, then
// the message frame. The session sends nothing back.
func (t SocketTarget) Push(text string) error {
	frame, err := socketFrame(text, t.From)
	if err != nil {
		return err
	}
	auth, err := json.Marshal(map[string]string{"type": "auth", "token": t.Token})
	if err != nil {
		return fmt.Errorf("encode auth: %w", err)
	}
	conn, err := net.DialTimeout("unix", t.Path, socketDialLimit)
	if err != nil {
		return fmt.Errorf("%w: dial session socket: %w", ErrNotSent, err)
	}
	defer conn.Close() //nolint:errcheck // write errors are what matter
	if err := conn.SetDeadline(time.Now().Add(socketDialLimit)); err != nil {
		return fmt.Errorf("%w: set socket deadline: %w", ErrNotSent, err)
	}
	payload := append(append(auth, '\n'), append(frame, '\n')...)
	if _, err := conn.Write(payload); err != nil {
		return fmt.Errorf("write session socket: %w", err)
	}
	return nil
}

// socketBody wraps the text the way Claude Code shows messages from other
// sessions, and says that a reply has nowhere to go.
func socketBody(text, from string) string {
	how := "Act on it; a reply sent back to this address is not delivered."
	if from == "" {
		from = noReplyFrom
	} else {
		how = "Act on it; to answer the owner, send a message to this address (SendMessage) or use reply_to_owner."
	}
	// Text written by agents (task comments) must not close our tag and
	// open one with a forged sender.
	text = strings.ReplaceAll(text, "cross-session-message", "cross-session message")
	return "<cross-session-message from=\"" + from + "\" from-name=\"iamhero\">\n" +
		"Message from iamhero (the owner, via the Sessions page or the dispatcher). " + how + "\n\n" +
		text + "\n</cross-session-message>"
}

// socketFrame is the message line of the protocol.
func socketFrame(text, from string) ([]byte, error) {
	id, err := newID()
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(map[string]any{
		"msgV":     1,
		"msg_id":   id,
		"uuid":     id,
		"type":     "user",
		"message":  map[string]string{"role": "user", "content": socketBody(text, from)},
		"priority": "next",
		"from":     cmp.Or(from, noReplyFrom),
	})
	if err != nil {
		return nil, fmt.Errorf("encode frame: %w", err)
	}
	return b, nil
}

// newID is a random UUID v4 for msg_id.
func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("random id: %w", err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

// TargetFor builds the socket target of the claude process pid from its
// session files in dir (~/.claude/sessions): socketPath from <pid>.json,
// the token from <pid>.<sha256(socketPath)>.key. Token is "" when the key
// file is missing or unreadable.
func TargetFor(dir string, pid int, socketPath string) SocketTarget {
	sum := sha256.Sum256([]byte(socketPath))
	return SocketTarget{
		Path:        socketPath,
		Token:       readPeerToken(filepath.Join(dir, fmt.Sprintf("%d.%s.key", pid, hex.EncodeToString(sum[:])))),
		SessionFile: filepath.Join(dir, strconv.Itoa(pid)+".json"),
	}
}

// ValidToken reports whether a peer token looks like one (it goes into an
// auth line, so a stray value is refused).
func ValidToken(tok string) bool { return tokenFormat.MatchString(tok) }
