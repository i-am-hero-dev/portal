package runnercli

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func fakeEnv(goos string, cmds map[string]string, files map[string]string) machineEnv {
	return machineEnv{
		goos: goos,
		run: func(_ context.Context, name string, _ ...string) (string, error) {
			if out, ok := cmds[name]; ok {
				return out, nil
			}
			return "", errors.New("not found")
		},
		readFile: func(p string) ([]byte, error) {
			if s, ok := files[p]; ok {
				return []byte(s), nil
			}
			return nil, errors.New("no file")
		},
		hostname: func() (string, error) { return "host.local", nil },
		username: func() string { return "alice" },
	}
}

func TestReadMachine_Mac(t *testing.T) {
	m := readMachine(fakeEnv("darwin", map[string]string{
		"scutil":          "Alice's Mac Studio\n",
		"sw_vers":         "15.2\n",
		"system_profiler": "Hardware:\n\n    Hardware Overview:\n\n      Model Name: Mac Studio\n      Model Identifier: Mac14,13\n      Chip: Apple M2 Ultra\n",
	}, nil))
	assert.Equal(t, "Alice's Mac Studio", m.Computer)
	assert.Equal(t, "alice", m.User)
	assert.Equal(t, "Mac Studio (Apple M2 Ultra)", m.Model)
	assert.Equal(t, "macOS 15.2", m.OS)
}

// Without system_profiler the model identifier stands in; without scutil the
// host name does.
func TestReadMachine_MacFallbacks(t *testing.T) {
	m := readMachine(fakeEnv("darwin", map[string]string{"sysctl": "Mac14,13\n"}, nil))
	assert.Equal(t, "host.local", m.Computer)
	assert.Equal(t, "Mac14,13", m.Model)
	assert.Equal(t, "darwin", m.OS, "no sw_vers: the platform name")
}

func TestReadMachine_Linux(t *testing.T) {
	m := readMachine(fakeEnv("linux", nil, map[string]string{
		"/sys/devices/virtual/dmi/id/product_name": "NUC11PAHi7\n",
		"/etc/os-release":                          "NAME=\"Ubuntu\"\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\n",
	}))
	assert.Equal(t, "host.local", m.Computer)
	assert.Equal(t, "NUC11PAHi7", m.Model)
	assert.Equal(t, "Ubuntu 24.04.1 LTS", m.OS)
}

func TestReadMachine_NothingReadableStillAnswers(t *testing.T) {
	m := readMachine(fakeEnv("linux", nil, nil))
	assert.Equal(t, "host.local", m.Computer)
	assert.Empty(t, m.Model)
	assert.Equal(t, "linux", m.OS)
}
