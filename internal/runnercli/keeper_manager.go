package runnercli

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/i-am-hero-dev/agents/transport"
	"go.uber.org/zap"
)

// keeperUnattended ends the agent of a runner that never came back. The time
// the machine sleeps does not count. The hub gives a session up long before, after
// model.ReadoptionTimeout, so nobody can take such an agent back.
const keeperUnattended = 24 * time.Hour

// ManagerKeeper runs each keeper under a separate user service. The service
// manager sees only the executable and the private rendezvous socket.
func ManagerKeeper(binary, dir string) *transport.Keeper {
	return &transport.Keeper{
		KeeperArgv: []string{binary, "keep"}, Dir: dir, Tracker: "claude",
		Launcher: launchManagedKeeper, StartTimeout: 20 * time.Second, Unattended: keeperUnattended,
	}
}

func launchManagedKeeper(ctx context.Context, spec transport.KeeperLaunch) (transport.StartedKeeper, error) {
	var started transport.StartedKeeper
	if !filepath.IsAbs(spec.Path) || len(spec.Args) < 2 || spec.Args[0] != "keep" {
		return started, errors.New("keeper requires an absolute executable and keep subcommand")
	}
	dir, err := os.MkdirTemp("/tmp", "ihk-")
	if err != nil {
		return started, fmt.Errorf("keeper rendezvous: %w", err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "launch.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return started, fmt.Errorf("listen for keeper: %w", err)
	}
	defer listener.Close()
	stopWait := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stopWait()
	label := "dev.iamhero.keeper." + filepath.Base(dir)
	started.Stop = func(stopCtx context.Context) error {
		return stopKeeperJob(stopCtx, label)
	}
	if err = startKeeperJob(ctx, label, spec.Path, socket); err != nil {
		if ctx.Err() != nil {
			cleanupKeeperJob(ctx, label, started)
		}
		return transport.StartedKeeper{}, err
	}
	pid, err := handoffKeeper(ctx, listener, spec)
	if err != nil {
		cleanupKeeperJob(ctx, label, started)
		return transport.StartedKeeper{}, fmt.Errorf("keeper handoff: %w", err)
	}
	started.PID = pid
	return started, nil
}

func cleanupKeeperJob(ctx context.Context, label string, started transport.StartedKeeper) {
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := started.Stop(stopCtx); err != nil {
		zap.L().Warn("stop failed keeper launch", zap.String("job", label), zap.Error(err))
	}
}

func handoffKeeper(ctx context.Context, listener *net.UnixListener, spec transport.KeeperLaunch) (int, error) {
	conn, err := listener.AcceptUnix()
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, err
	}
	var pid int
	var peerErr error
	if err := raw.Control(func(fd uintptr) { pid, peerErr = keeperPeerPID(int(fd)) }); err != nil {
		return 0, err
	}
	if peerErr != nil || pid < 1 {
		return 0, fmt.Errorf("invalid keeper peer: %v", peerErr)
	}
	// cmd/iamhero execs in place, so the library can verify this PID against
	// keeper.json before taking over the agent's controller.
	return pid, json.NewEncoder(conn).Encode(struct{ Args, Env []string }{spec.Args[1:], spec.Env})
}

func launchDomain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func startKeeperJob(ctx context.Context, label, binary, socket string) error {
	return startUserJob(ctx, label, []string{binary, "keep", "-launch-socket", socket})
}

func startUserJob(ctx context.Context, label string, argv []string) error {
	switch keeperManager() {
	case "launchd":
		pruneKeeperJobs(ctx)
		path, err := writeJobFile(label, argv)
		if err != nil {
			return err
		}
		// launchd has read the file once bootstrap returns.
		defer os.RemoveAll(filepath.Dir(path))
		return runManager(ctx, "/bin/launchctl", "bootstrap", launchDomain(), path)
	case "systemd":
		// systemd expands specifiers and environment references in ExecStart.
		escape := strings.NewReplacer("%", "%%", "$", "$$")
		args := []string{"--user", "--collect", "--service-type=oneshot", "--no-block", "--property=TimeoutStartSec=infinity",
			"--unit=" + label, "--"}
		for _, arg := range argv {
			args = append(args, escape.Replace(arg))
		}
		return runManager(ctx, "/usr/bin/systemd-run", args...)
	default:
		return errors.New("keeper service manager unavailable")
	}
}

// writeJobFile writes the launchd job into a private folder in /tmp, never into
// the runner's data folder: launchd refuses a file whose owner it cannot trust,
// and every file on an external volume mounted without owners is such a file.
func writeJobFile(label string, argv []string) (string, error) {
	var plist bytes.Buffer
	plist.WriteString(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>Label</key><string>`)
	plist.WriteString(label)
	plist.WriteString(`</string><key>RunAtLoad</key><true/><key>ProgramArguments</key><array>`)
	for _, arg := range argv {
		plist.WriteString("<string>")
		if err := xml.EscapeText(&plist, []byte(arg)); err != nil {
			return "", fmt.Errorf("encode job: %w", err)
		}
		plist.WriteString("</string>")
	}
	plist.WriteString("</array></dict></plist>")
	dir, err := os.MkdirTemp("/tmp", "ihj-")
	if err != nil {
		return "", fmt.Errorf("job folder: %w", err)
	}
	path := filepath.Join(dir, "job.plist")
	if err = os.WriteFile(path, plist.Bytes(), 0o600); err != nil {
		return "", errors.Join(fmt.Errorf("write job: %w", err), os.RemoveAll(dir))
	}
	return path, nil
}

func stopKeeperJob(ctx context.Context, label string) error {
	if keeperManager() == "launchd" {
		return runManager(ctx, "/bin/launchctl", "bootout", launchDomain()+"/"+label)
	}
	return runManager(ctx, "/usr/bin/systemctl", "--user", "stop", label+".service")
}

func runManager(ctx context.Context, path string, args ...string) error {
	out, err := exec.CommandContext(ctx, path, args...).CombinedOutput() //nolint:gosec // fixed system binaries and separate argv
	if err != nil {
		return fmt.Errorf("%s: %w: %s", path, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Finished RunAtLoad jobs stay registered in the user's launchd domain.
func pruneKeeperJobs(ctx context.Context) {
	out, err := execOutput(ctx, "/bin/launchctl", "list")
	if err != nil {
		zap.L().Warn("list keeper jobs", zap.Error(err))
		return
	}
	own := regexp.MustCompile(`^dev\.iamhero\.keeper\.ihk-[0-9]+$`)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] == "-" && fields[1] != "-" && own.MatchString(fields[2]) {
			if err := stopKeeperJob(ctx, fields[2]); err != nil {
				zap.L().Warn("prune keeper", zap.String("job", fields[2]), zap.Error(err))
			}
		}
	}
}
