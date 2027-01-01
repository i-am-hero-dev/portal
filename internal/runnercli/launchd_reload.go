package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"
)

// The agent used to be a Background job. On a busy Mac macOS gives such a job
// almost no CPU, disk or network: the runner was silent for minutes while the
// sessions it serves worked, and iamhero took them for closed. A Standard job
// keeps up, and still gives way to the apps in front.
const (
	backgroundType = "<key>ProcessType</key><string>Background</string>"
	standardType   = "<key>ProcessType</key><string>Standard</string>"
)

func withStandardType(plist string) string {
	return strings.Replace(plist, backgroundType, standardType, 1)
}

const (
	reloadLabel = "dev.iamhero.runner-reload"
	// reloadWait is how long serve waits to be replaced before it goes on.
	reloadWait = time.Minute
	// reloadStart is how long the job may take to start. A later one does
	// nothing: serve is about to take work, and the reload would cut it off.
	reloadStart = 45 * time.Second
	// The old agent may take its ExitTimeOut (90 s) to leave.
	reloadTries = 20
	reloadPause = 5 * time.Second
)

// LeaveBackground replaces a Background agent, which a self-update leaves in
// place because launchd reads the definition only when it loads one. Serve
// calls it before it takes work, so no run is cut off. The reload stops this
// very process, so a separate job does it.
func LeaveBackground(ctx context.Context, log *zap.Logger) {
	// launchd names the job it started; a serve run by hand is not the agent.
	// Its children inherit the name, but not launchd as the parent.
	if os.Getenv("XPC_SERVICE_NAME") != LaunchdLabel || os.Getppid() != 1 {
		return
	}
	p, err := PlistPath()
	if err != nil {
		return
	}
	have, err := os.ReadFile(p) //nolint:gosec // our own plist
	if err != nil || withStandardType(string(have)) == string(have) {
		return
	}
	exe, err := os.Executable()
	if err == nil {
		err = startUserJob(ctx, reloadLabel, []string{exe, "reload-agent", strconv.FormatInt(utc.Now().Add(reloadStart).Unix(), 10)})
	}
	if err != nil {
		log.Warn("the agent stays a background job, messages may be late on a busy computer", zap.Error(err))
		return
	}
	log.Info("reloading the agent: it stops being a background job")
	select {
	case <-ctx.Done():
	case <-time.After(reloadWait):
		log.Warn("the agent was not reloaded, going on as a background job")
	}
}

// ReloadAgent is the separate job of LeaveBackground; notAfter is the unix time
// by which it must have started. Nobody sees its output, so a failure goes to
// the runner's log.
func ReloadAgent(notAfter string) error {
	err := reloadInTime(notAfter)
	if err != nil {
		err = errors.Join(err, appendLog(LogPath(), "reload-agent: "+err.Error()))
	}
	// The job removes itself last: this ends the process.
	return errors.Join(err, launchctl("bootout", launchDomain()+"/"+reloadLabel))
}

func reloadInTime(notAfter string) error {
	p, err := PlistPath()
	if err != nil {
		return err
	}
	last, err := strconv.ParseInt(notAfter, 10, 64)
	if err != nil {
		return fmt.Errorf("latest start: %w", err)
	}
	if utc.Now().Unix() > last {
		return errors.New("started too late, the agent stays a background job until its next start")
	}
	return loadAsStandard(p, LaunchdLabel, reloadPause)
}

func appendLog(path, line string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // our own log
	if err != nil {
		return fmt.Errorf("open log: %w", err)
	}
	_, err = fmt.Fprintf(f, "%s %s\n", utc.Now().Format(time.RFC3339), line)
	return errors.Join(err, f.Close())
}

// loadAsStandard loads the agent as a Standard job. It tries for minutes: between
// the stop and the start no runner serves this computer. When it fails, the old
// definition goes back to disk, so the agent's next start tries again. An agent
// that is a Standard job already is left alone.
func loadAsStandard(p, label string, pause time.Duration) error {
	have, err := os.ReadFile(p) //nolint:gosec // our own plist
	if err != nil {
		return fmt.Errorf("read plist: %w", err)
	}
	want := withStandardType(string(have))
	if want == string(have) {
		return nil
	}
	for range reloadTries {
		if err = loadAgent(p, want, launchDomain(), label); err == nil {
			return nil
		}
		time.Sleep(pause)
	}
	return errors.Join(err, os.WriteFile(p, have, 0o644)) //nolint:gosec // launchd reads it
}
