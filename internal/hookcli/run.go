package hookcli

import (
	"context"
	"io"
	"os"
	"os/exec"
	"time"
)

// bgEnv marks the detached child: its stdin is the payload file, and it does
// the network work.
const bgEnv = "IAMHERO_HOOK_BG"

// maxPayload bounds what the hook reads from stdin.
const maxPayload = 16 << 20

// bgDeadline bounds the whole detached child (event 3 s + transcript 30 s +
// git calls, with margin) so a stuck hub cannot leave processes behind.
const bgDeadline = 60 * time.Second

// Main is `iamhero hook`. It always returns 0 and never prints.
//
// Claude Code waits for hooks, and Stop hooks block the session, so Main does
// only fast local work (the channel session file) and then re-executes the
// same binary detached (new session, payload in a 0600 file used as its
// stdin) to do the HTTP work. Detaching replaces the shell script's
// background subshells, and the parent returns within milliseconds whatever
// the hub does.
func Main(ctx context.Context, stdin io.Reader) int {
	cfg, ok := LoadConfig()
	if !ok {
		return 0
	}
	payload, err := io.ReadAll(io.LimitReader(stdin, maxPayload))
	if err != nil || len(payload) == 0 {
		return 0
	}
	if piDeniedForHome(payload) {
		return 0 // a Pi folder the owner has not allowed: nothing leaves
	}
	if os.Getenv(bgEnv) == "1" {
		bg, cancel := context.WithTimeout(ctx, bgDeadline)
		defer cancel()
		SendEvent(bg, cfg, payload)
		SendSeen(bg, cfg, payload)
		SendTranscript(bg, cfg, payload)
		return 0
	}
	ensureStateDir(cfg.StateDir)
	RecordSessionForChannel(cfg.StateDir, os.Getppid(), payload)
	spawnBackground(cfg, payload)
	return 0
}

// spawnBackground starts the detached child with the payload as its stdin.
func spawnBackground(cfg Config, payload []byte) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	// The payload can exceed a pipe buffer and the parent must not wait for
	// the child, so it goes through a file the child reads and removes.
	f, err := os.CreateTemp(cfg.StateDir, "payload-*.json")
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }() // the child has its own descriptor
	if _, err := f.Write(payload); err != nil {
		_ = os.Remove(f.Name()) // half-written payload is useless
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		_ = os.Remove(f.Name())
		return
	}
	cmd := exec.Command(exe, "hook")
	cmd.Env = append(os.Environ(), bgEnv+"=1")
	cmd.Stdin = f
	detach(cmd)
	if err := cmd.Start(); err != nil {
		_ = os.Remove(f.Name())
		return
	}
	_ = cmd.Process.Release() // never waited for: the child outlives us
	// The file is unlinked once the child has opened it; on unix it stays
	// readable through the child's descriptor.
	_ = os.Remove(f.Name())
}
