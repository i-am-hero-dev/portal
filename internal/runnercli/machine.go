package runnercli

import (
	"context"
	"os"
	"os/user"
	"runtime"
	"strings"
	"sync"
	"time"

	"iamhero.dev/internal/runner/model"
)

// machineEnv is what the machine identity is read from. A struct of
// functions, so the readers are tested with fakes on any OS.
type machineEnv struct {
	goos     string
	run      cmdOutput
	readFile func(string) ([]byte, error)
	hostname func() (string, error)
	username func() string
}

func realMachineEnv() machineEnv {
	return machineEnv{goos: runtime.GOOS, run: execOutput, readFile: os.ReadFile, hostname: os.Hostname, username: osUser}
}

func osUser() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return os.Getenv("USER")
}

// machineOnce keeps the identity for the life of the process: the commands
// behind it (system_profiler takes a second or two) run once, not at every
// 30-second hello. A rename of the computer shows after the runner restarts.
var (
	machineOnce sync.Once
	machineInfo model.Machine
)

// MachineIdentity returns who this machine is.
func MachineIdentity() model.Machine {
	machineOnce.Do(func() { machineInfo = readMachine(realMachineEnv()) })
	return machineInfo
}

// readMachine collects the four fields. A field that cannot be read is left
// empty (the hub shows what it has); nothing here fails the hello.
func readMachine(e machineEnv) model.Machine {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m := model.Machine{User: e.username()}
	switch e.goos {
	case "darwin":
		m.Computer = cmdFirstLine(ctx, e.run, "scutil", "--get", "ComputerName")
		m.Model = macModel(ctx, e)
		if v := cmdFirstLine(ctx, e.run, "sw_vers", "-productVersion"); v != "" {
			m.OS = "macOS " + v
		}
	case "linux":
		m.Model = strings.TrimSpace(readText(e, "/sys/devices/virtual/dmi/id/product_name"))
		m.OS = osReleaseName(readText(e, "/etc/os-release"))
	}
	if m.Computer == "" {
		m.Computer, _ = e.hostname()
	}
	if m.OS == "" {
		m.OS = e.goos
	}
	return m.Clean()
}

func cmdFirstLine(ctx context.Context, run cmdOutput, name string, args ...string) string {
	out, err := run(ctx, name, args...)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.SplitN(strings.TrimSpace(out), "\n", 2)[0])
}

func readText(e machineEnv, path string) string {
	b, err := e.readFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

// macModel reads "Model Name" and "Chip" from system_profiler ("Mac Studio
// (Apple M2 Ultra)"), and falls back to the model identifier ("Mac14,13").
func macModel(ctx context.Context, e machineEnv) string {
	out, err := e.run(ctx, "system_profiler", "SPHardwareDataType")
	var name, chip string
	if err == nil {
		for _, line := range strings.Split(out, "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
			switch {
			case !ok:
			case k == "Model Name":
				name = strings.TrimSpace(v)
			case k == "Chip" || k == "Processor Name":
				chip = strings.TrimSpace(v)
			}
		}
	}
	switch {
	case name != "" && chip != "":
		return name + " (" + chip + ")"
	case name != "":
		return name
	}
	return cmdFirstLine(ctx, e.run, "sysctl", "-n", "hw.model")
}

// osReleaseName is PRETTY_NAME of /etc/os-release without its quotes.
func osReleaseName(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}
