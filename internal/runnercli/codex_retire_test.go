package runnercli

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/i-am-hero-dev/agents/host"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// daemonData is a data folder with these daemons, the last of them current.
func daemonData(t *testing.T, instances ...string) (string, *host.Registry) {
	t.Helper()
	data, err := os.MkdirTemp("/tmp", "ihr-") // a socket path is short
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, os.RemoveAll(data)) })
	for _, i := range instances {
		require.NoError(t, os.MkdirAll(filepath.Join(data, "codex", i), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(data, "codex", "current"), []byte(i), 0o600))
	}
	reg, err := host.OpenRegistry(filepath.Join(data, "keeper-registry"))
	require.NoError(t, err)
	return data, reg
}

type stops struct {
	labels []string
	err    error
}

func (s *stops) stop(_ context.Context, label string) error {
	s.labels = append(s.labels, label)
	return s.err
}

func TestCodexDaemon_AnUnusedOldOneIsStopped(t *testing.T) {
	data, reg := daemonData(t, "instance-1", "instance-2", "instance-3")
	row := &host.Record{Spec: host.Spec{ID: newUUID(), Options: map[string]string{"daemon": "instance-2"}}}
	require.NoError(t, reg.Save(*row))
	s := &stops{}

	retireDaemons(t.Context(), data, zap.NewNop(), s.stop)
	assert.Equal(t, []string{"dev.iamhero.codex.instance-1"}, s.labels)
	assert.NoDirExists(t, filepath.Join(data, "codex", "instance-1"))
	assert.DirExists(t, filepath.Join(data, "codex", "instance-2"), "it has a saved session")

	require.NoError(t, reg.Delete(row.Spec.ID))
	retireDaemons(t.Context(), data, zap.NewNop(), s.stop)
	assert.Equal(t, []string{"dev.iamhero.codex.instance-1", "dev.iamhero.codex.instance-2"}, s.labels)
	assert.DirExists(t, filepath.Join(data, "codex", "instance-3"), "the current one")

	require.NoError(t, os.Remove(filepath.Join(data, "codex", "current")))
	retireDaemons(t.Context(), data, zap.NewNop(), s.stop)
	assert.Len(t, s.labels, 2, "without the current one nothing is known to be old")
}

// A daemon with the higher limit may have a session that is being set up and has no row yet.
func TestCodexDaemon_OneWithTheHigherLimitIsNotStopped(t *testing.T) {
	data, _ := daemonData(t, "instance-1", "instance-2")
	require.NoError(t, os.WriteFile(filepath.Join(data, "codex", "instance-1", filesRaised), nil, 0o600))
	s := &stops{}
	retireDaemons(t.Context(), data, zap.NewNop(), s.stop)
	assert.Empty(t, s.labels)
}

// A runner that starts again stops what an earlier one left unused.
func TestCodexDaemon_ARestartStopsTheUnusedOne(t *testing.T) {
	data, _ := daemonData(t, "instance-1", "instance-2")
	s := &stops{}
	real := stopCodexDaemon
	stopCodexDaemon = s.stop
	t.Cleanup(func() { stopCodexDaemon = real })

	_, detach := openKeeperPool(t.Context(), NewClient("http://127.0.0.1:1", "t"), &Config{DataDir: data}, zap.NewNop(), nil)
	t.Cleanup(detach)
	assert.Equal(t, []string{"dev.iamhero.codex.instance-1"}, s.labels)
	assert.DirExists(t, filepath.Join(data, "codex", "instance-2"))
}

func TestCodexDaemon_AnUnreadableRowStopsNothing(t *testing.T) {
	data, _ := daemonData(t, "instance-1", "instance-2")
	require.NoError(t, os.WriteFile(filepath.Join(data, "keeper-registry", newUUID()+".json"), []byte("{"), 0o600))
	s := &stops{}
	retireDaemons(t.Context(), data, zap.NewNop(), s.stop)
	assert.Empty(t, s.labels)
}

func TestCodexDaemon_AFailedStopIsTriedAgain(t *testing.T) {
	data, _ := daemonData(t, "instance-1", "instance-2")
	old := filepath.Join(data, "codex", "instance-1")
	var listen net.ListenConfig
	l, err := listen.Listen(t.Context(), "unix", filepath.Join(old, "rpc"))
	require.NoError(t, err)
	s := &stops{err: errors.New("no answer")}

	retireDaemons(t.Context(), data, zap.NewNop(), s.stop)
	assert.DirExists(t, old, "it still answers")

	require.NoError(t, l.Close()) // it has ended: a stop that fails says nothing more
	retireDaemons(t.Context(), data, zap.NewNop(), s.stop)
	assert.NoDirExists(t, old)
	assert.Len(t, s.labels, 2)
}
