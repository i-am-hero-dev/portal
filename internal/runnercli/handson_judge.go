package runnercli

import (
	"context"
	"fmt"
	"os"

	"go.uber.org/zap"
)

// newJudge asks with the given Claude login; nil when the owner switched the
// judge off on this machine.
func newJudge(cfg *Config, login string) *judge {
	if cfg.NoJudge {
		return nil
	}
	return &judge{Ask: askClaude(login)}
}

// hostedJudge decides for the sessions this runner hosts, on its default login,
// read again for each request because the owner may change it.
func hostedJudge(cfg *Config) *judge {
	if cfg.NoJudge {
		return nil
	}
	return &judge{Ask: func(ctx context.Context, name, system, prompt string) (string, error) {
		login, err := cfg.LoginDir(os.Getenv, homeDir(), "")
		if err != nil {
			return "", fmt.Errorf("login of the judge: %w", err)
		}
		return askClaude(login)(ctx, name, system, prompt)
	}}
}

// judgeFor returns the judge of a terminal session and where it records.
func (l *Loop) judgeFor(login string) (*judge, judgeLedger) {
	hub, ok := l.Hub.(judgeLedger)
	if !ok {
		return nil, nil
	}
	return newJudge(l.Cfg, login), hub
}

// openDoor starts the judge of the session. Without one the owner answers in
// the terminal, as before.
func (h *HandsOn) openDoor(ctx context.Context) (settings []string, closeDoor func()) {
	none := func() {}
	if h.Judge == nil || h.Hub == nil {
		return nil, none
	}
	binary, err := os.Executable()
	if err != nil {
		zap.L().Warn("no judge for this session", zap.Error(err))
		return nil, none
	}
	d := &judgeDoor{hub: h.Hub, judge: h.Judge, run: h.Run, session: h.SessionID, folder: h.Folder, busy: h.judging}
	if err = d.open(ctx); err != nil {
		zap.L().Warn("no judge for this session", zap.String("run", h.Run.ID), zap.Error(err))
		return nil, none
	}
	raw, err := d.settings(binary)
	if err != nil {
		d.close()
		return nil, none
	}
	return []string{"--settings", raw}, d.close
}

// judging keeps the run from "waiting for you" while a judge looks at the
// request, though the terminal already shows the dialog.
func (h *HandsOn) judging(on, settled bool) {
	h.mu.Lock()
	if on {
		h.judged++
		h.mu.Unlock()
		return
	}
	h.judged--
	if settled && h.judged == 0 {
		h.status = "working" // herdr says so at the next poll
	}
	ch := h.changed
	h.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default: // one signal is already waiting
		}
	}
}
