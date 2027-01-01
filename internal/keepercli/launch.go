// Package keepercli implements the keep command shared by the CLI and its test launcher.
package keepercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/i-am-hero-dev/agents/keeper"
)

const keeperLaunchDeadline = 5 * time.Second

// keeperLaunch is the in-memory handoff from a managed keeper's launcher.
type keeperLaunch struct {
	Args []string
	Env  []string
}

// ErrKeeperUsage asks the CLI to print its usage.
var ErrKeeperUsage = errors.New("invalid keeper launch arguments")

// RunKeeper implements the keep subcommand, including its managed bootstrap.
func RunKeeper(ctx context.Context, args []string) (int, error) {
	if len(args) == 0 || args[0] != "-launch-socket" {
		return keeper.Main(args, os.Stderr), nil
	}
	if len(args) != 2 {
		return 2, ErrKeeperUsage
	}
	return 0, execManagedKeeper(ctx, args[1])
}

// execManagedKeeper keeps the PID assigned by the manager when it replaces
// the bootstrap process. Agent arguments and environment stay off disk.
func execManagedKeeper(ctx context.Context, path string) error {
	launch, err := readKeeperLaunch(ctx, path)
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("keeper executable: %w", err)
	}
	argv := append([]string{executable, "keep"}, launch.Args...)
	if err = syscall.Exec(executable, argv, launch.Env); err != nil {
		return fmt.Errorf("exec keeper: %w", err)
	}
	return nil
}

// readKeeperLaunch accepts a socket in a private directory owned by this user.
func readKeeperLaunch(ctx context.Context, path string) (keeperLaunch, error) {
	var launch keeperLaunch
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) || clean != path {
		return launch, errors.New("keeper launch socket must be an absolute, clean path")
	}
	dir, err := os.Lstat(filepath.Dir(clean)) //nolint:gosec // G703: inspect the caller-selected directory itself to verify ownership and mode.
	if err != nil {
		return launch, fmt.Errorf("keeper launch directory: %w", err)
	}
	owner, ok := dir.Sys().(*syscall.Stat_t)
	if !ok || int(owner.Uid) != os.Getuid() || !dir.IsDir() || dir.Mode().Perm() != 0o700 {
		return launch, errors.New("keeper launch directory must be private and owned by this user")
	}
	socket, err := os.Lstat(clean) //nolint:gosec // G703: lstat rejects symlinks and non-sockets in the verified private directory.
	if err != nil {
		return launch, fmt.Errorf("keeper launch socket: %w", err)
	}
	if socket.Mode()&os.ModeSocket == 0 {
		return launch, errors.New("keeper launch path must be a Unix socket")
	}
	ctx, cancel := context.WithTimeout(ctx, keeperLaunchDeadline)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", clean)
	if err != nil {
		return launch, fmt.Errorf("open keeper launch socket: %w", err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err = conn.SetReadDeadline(deadline); err != nil {
		return launch, fmt.Errorf("set keeper launch deadline: %w", err)
	}
	const maxLaunchSize = 1 << 20
	body, err := io.ReadAll(io.LimitReader(conn, maxLaunchSize+1))
	if err != nil {
		return launch, fmt.Errorf("read keeper launch: %w", err)
	}
	if len(body) > maxLaunchSize {
		return launch, errors.New("keeper launch is too large")
	}
	if err = json.Unmarshal(body, &launch); err != nil {
		return launch, errors.New("invalid keeper launch")
	}
	if len(launch.Args) == 0 || launch.Args[0] != "-dir" || launch.Env == nil {
		return launch, errors.New("keeper launch requires arguments and an explicit environment")
	}
	for _, arg := range launch.Env {
		if key, _, found := strings.Cut(arg, "="); !found || key == "" || strings.ContainsRune(arg, '\x00') {
			return launch, errors.New("invalid keeper launch environment")
		}
	}
	return launch, nil
}
