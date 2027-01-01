package sessionrelay

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"iamhero.dev/pkg/utc"
)

// PiPrefix marks a Hero session id that stands for a Pi session.
const PiPrefix = "pi-"

// PiSession is one Pi session whose iamhero extension is listening.
type PiSession struct {
	PID       int
	SessionID string // hub id: PiPrefix + Pi's own session id
	Cwd       string
	Busy      bool
	Sock      string
}

// piInfo is the <pid>.json the extension writes.
type piInfo struct {
	PID       int    `json:"pid"`
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
	Protocol  int    `json:"protocol"`
	Busy      bool   `json:"busy"`
}

// PiDir is the folder the extension writes into.
func PiDir(home string) string { return filepath.Join(home, ".config", "iamhero", "pi") }

// DiscoverPi lists the live Pi sessions in dir. A session is kept only when
// the pid in the file name and inside agree, the process is alive, the
// protocol is one we speak, and the socket is ours. Pi session ids that do
// not fit the hub's id rule are skipped.
func DiscoverPi(dir string, alive func(int) bool) []PiSession {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil
	}
	var out []PiSession
	for _, f := range files {
		pid, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(f), ".json"))
		if err != nil {
			continue
		}
		b, err := os.ReadFile(f) //nolint:gosec // our own folder
		if err != nil {
			continue
		}
		var in piInfo
		if json.Unmarshal(b, &in) != nil || in.PID != pid || in.Protocol != 1 || !alive(pid) || !validPiID(in.SessionID) {
			continue
		}
		sock := filepath.Join(dir, strconv.Itoa(pid)+".sock")
		if !ownSocket(sock) {
			continue
		}
		out = append(out, PiSession{PID: pid, SessionID: PiPrefix + in.SessionID, Cwd: in.Cwd, Busy: in.Busy, Sock: sock})
	}
	return out
}

func validPiID(id string) bool {
	if id == "" || len(id) > 100 {
		return false
	}
	for _, r := range id {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_'
		if !ok {
			return false
		}
	}
	return true
}

// piPush sends one message to a Pi session and waits for it to be taken.
// It returns the open connection, on which the final answer arrives later.
// errNotSent: nothing reached Pi; any other error: unknown.
//
// The frame names the Pi session the hub meant (piID, without the hub
// prefix) so the extension can refuse a message when the process now runs
// another session (/new, /resume, /fork), and deliverAs says how a busy Pi
// takes it ("followUp" or "steer"). The extension also dedups by id.
func piPush(sock, id, piID, text, deliverAs string) (net.Conn, *bufio.Reader, error) {
	conn, r, ack, err := piAsk(sock, map[string]any{"id": id, "sessionId": piID, "text": text, "deliverAs": deliverAs})
	if err != nil {
		return nil, nil, err
	}
	if !ack.OK {
		_ = conn.Close() //nolint:errcheck // refused
		return nil, nil, fmt.Errorf("%w: pi refused: %s", errNotSent, ack.Error)
	}
	return conn, r, nil
}

// errPiNoAnswer: Pi has no answer to the message and will have none.
var errPiNoAnswer = errors.New("pi keeps no answer")

// piAwait asks for the answer to a message Pi took on an earlier connection. It
// returns the open connection, on which the answer arrives, at once or when the
// run ends. An extension older than version 7 takes the frame for a repeat.
func piAwait(sock, id, piID string) (net.Conn, *bufio.Reader, error) {
	conn, r, ack, err := piAsk(sock, map[string]any{"id": id, "sessionId": piID, "await": true})
	if err != nil {
		return nil, nil, err
	}
	if !ack.OK || ack.Dup {
		_ = conn.Close() //nolint:errcheck // nothing more comes
		reason := ack.Error
		if ack.Dup {
			reason = "its extension is too old, run iamhero pi install and /reload"
		}
		return nil, nil, fmt.Errorf("%w: %s", errPiNoAnswer, reason)
	}
	return conn, r, nil
}

// piAck is the first line Pi answers a frame with.
type piAck struct {
	OK    bool   `json:"ok"`
	Dup   bool   `json:"dup"`
	Error string `json:"error"`
}

// piAsk sends one frame and reads its ack. errNotSent: nothing reached Pi.
func piAsk(sock string, frame map[string]any) (net.Conn, *bufio.Reader, piAck, error) {
	var ack piAck
	conn, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		return nil, nil, ack, fmt.Errorf("%w: %v", errNotSent, err)
	}
	b, err := json.Marshal(frame)
	if err != nil {
		_ = conn.Close() //nolint:errcheck // nothing was sent
		return nil, nil, ack, fmt.Errorf("%w: %v", errNotSent, err)
	}
	if err = conn.SetDeadline(utc.Now().Add(10 * time.Second)); err != nil {
		_ = conn.Close() //nolint:errcheck // nothing was sent
		return nil, nil, ack, fmt.Errorf("%w: %v", errNotSent, err)
	}
	if _, err = conn.Write(append(b, '\n')); err != nil {
		_ = conn.Close() //nolint:errcheck // the error is returned
		if errors.Is(err, syscall.EPIPE) {
			return nil, nil, ack, fmt.Errorf("%w: %v", errNotSent, err)
		}
		return nil, nil, ack, err
	}
	r := bufio.NewReaderSize(conn, 64*1024)
	line, err := r.ReadBytes('\n')
	if err != nil || json.Unmarshal(line, &ack) != nil {
		_ = conn.Close() //nolint:errcheck // the error is returned
		return nil, nil, ack, fmt.Errorf("pi did not confirm: %v", err)
	}
	return conn, r, ack, nil
}

// errNotSent: the message surely did not reach Pi.
var errNotSent = errors.New("not sent")

// PiPong is a ping answer. Protocol is the wire protocol of the socket;
// ExtVersion is the version of the extension file the process loaded (the
// header version), 0 when the extension is too old to report it. They are
// separate: the protocol rarely changes, the file changes often, and doctor
// needs the file version to see a Pi that never ran /reload after an update.
type PiPong struct {
	Protocol   int
	ExtVersion int
	SessionID  string
}

// PiPing asks the extension behind sock whether it answers and which
// versions and session it runs. Used by doctor and status.
func PiPing(sock string) (PiPong, error) {
	conn, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		return PiPong{}, err
	}
	defer conn.Close() //nolint:errcheck // read-only probe
	if err = conn.SetDeadline(utc.Now().Add(3 * time.Second)); err != nil {
		return PiPong{}, err
	}
	if _, err = conn.Write([]byte(`{"ping":true}` + "\n")); err != nil {
		return PiPong{}, err
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return PiPong{}, err
	}
	var in struct {
		OK         bool   `json:"ok"`
		Version    int    `json:"version"`
		ExtVersion int    `json:"extVersion"`
		SessionID  string `json:"sessionId"`
	}
	if err = json.Unmarshal(line, &in); err != nil || !in.OK {
		return PiPong{}, fmt.Errorf("unexpected ping answer")
	}
	return PiPong{Protocol: in.Version, ExtVersion: in.ExtVersion, SessionID: in.SessionID}, nil
}
