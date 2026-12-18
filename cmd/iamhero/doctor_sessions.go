package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/sessionrelay"
	"iamhero.dev/pkg/utc"
)

// sessionChecks are the doctor lines for the session relay: whether it can
// run, and the state of its Claude, Codex and Pi sides on this machine.
// They are printed only, not sent to the hub.
func sessionChecks(ctx context.Context) []model.Check {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	var cs []model.Check
	if _, err = sessionrelay.HookToken(home); err != nil {
		return append(cs, model.Check{Name: "session relay", Level: model.CheckWarn, Detail: "off: " + err.Error(), Fix: "iamhero login"})
	}
	claude := sessionrelay.Discover(filepath.Join(home, ".claude", "sessions"), sessionrelay.ProcessAlive)
	cs = append(cs, model.Check{Name: "session relay", Level: model.CheckOK, Detail: strconv.Itoa(len(claude)) + " Claude session(s) reachable now"})

	if n, oldest := sessionrelay.OutboxStatus(sessionrelay.OutboxPath(home), utc.Now()); n > 0 {
		cs = append(cs, model.Check{Name: "reply outbox", Level: model.CheckWarn,
			Detail: strconv.Itoa(n) + " answer(s) not yet taken by the hub, oldest " + oldest.Round(time.Second).String() + "; the runner posts them again every 15 s",
			Fix:    "check the hub connection (iamhero doctor) and that iamhero serve is running"})
	} else {
		cs = append(cs, model.Check{Name: "reply outbox", Level: model.CheckOK, Detail: "empty"})
	}

	codex := sessionrelay.NewCodexLink(home)
	switch {
	case !codex.On():
		cs = append(cs, model.Check{Name: "codex channel", Level: model.CheckOK, Detail: "off (iamhero codex on to bring Hero messages to Codex threads)"})
	default:
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err = codex.Reachable(cctx)
		cancel()
		if err != nil {
			cs = append(cs, model.Check{Name: "codex channel", Level: model.CheckWarn, Detail: "on, but the Codex app-server daemon does not answer: " + err.Error(), Fix: "start Codex (codex app-server daemon start), or iamhero codex off"})
		} else {
			cs = append(cs, model.Check{Name: "codex channel", Level: model.CheckOK, Detail: "on, daemon answers"})
		}
	}

	ext := filepath.Join(home, ".pi", "agent", "extensions", "iamhero.ts")
	state, attention := piExtState(ext)
	pis := sessionrelay.DiscoverPi(sessionrelay.PiDir(home), sessionrelay.ProcessAlive)
	allow := sessionrelay.LoadPiAllow(sessionrelay.PiAllowFile(home))
	silent := 0
	var running []int
	for _, p := range pis {
		pong, perr := sessionrelay.PiPing(p.Sock)
		if perr != nil {
			silent++
			continue
		}
		running = append(running, pong.ExtVersion)
	}
	stale := piStaleSessions(ext, running)
	detail := state + "; " + strconv.Itoa(len(pis)) + " Pi session(s) listening, " + strconv.Itoa(len(allow)) + " allowed folder(s)"
	switch {
	case attention:
		cs = append(cs, model.Check{Name: "pi extension", Level: model.CheckWarn, Detail: detail, Fix: "iamhero pi status, then iamhero pi install (--force to replace), /reload in open Pi sessions"})
	case stale > 0:
		cs = append(cs, model.Check{Name: "pi extension", Level: model.CheckWarn, Detail: detail + "; " + strconv.Itoa(stale) + " running Pi session(s) use another extension version than the installed file", Fix: "/reload in those Pi sessions"})
	case silent > 0:
		cs = append(cs, model.Check{Name: "pi extension", Level: model.CheckWarn, Detail: detail + "; " + strconv.Itoa(silent) + " socket(s) do not answer", Fix: "/reload in those Pi sessions"})
	default:
		cs = append(cs, model.Check{Name: "pi extension", Level: model.CheckOK, Detail: detail})
	}
	return cs
}
