package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestReadForwards_OnlyTheContainerHost(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "forwards")
	fs, err := readForwards(p, "192.168.64.1")
	require.NoError(t, err)
	require.Empty(t, fs, "no file: no forwards")

	require.NoError(t, os.WriteFile(p, []byte("# test DBs\nmongo=192.168.64.1:55013\nredis=192.168.64.1:55014\n"), 0o600))
	fs, err = readForwards(p, "192.168.64.1")
	require.NoError(t, err)
	require.Len(t, fs, 2)
	require.Equal(t, 55013, fs[0].Port)
	require.Equal(t, "192.168.64.1:55013", fs[0].Target)

	for _, bad := range []string{"mongo=10.0.0.5:27017", "mongo=192.168.64.1", "Mongo=192.168.64.1:1", "x=example.com:443"} {
		require.NoError(t, os.WriteFile(p, []byte(bad+"\n"), 0o600))
		_, err := readForwards(p, "192.168.64.1")
		require.Error(t, err, bad)
	}
}

func TestServiceEnv_OnlyForAgentRuns(t *testing.T) {
	l := newLoop(t, (&scriptHub{folders: map[string]bool{}}).mock(t))
	l.VMHost = func(context.Context) (string, error) { return "192.168.64.1", nil }
	env, _ := l.serviceEnv(t.Context(), &proto.Run{ID: runA, Mode: model.ModeAuto}, l.Log)
	require.Contains(t, env, "IAMHERO_VM_HOST=192.168.64.1")
	require.Contains(t, env, "IAMHERO_FORWARDS="+l.forwardsFile(runA))
	hostEnv, _ := l.serviceEnv(t.Context(), &proto.Run{ID: runA, Mode: model.ModeTest}, l.Log)
	require.Empty(t, hostEnv, "host runs keep 127.0.0.1")
	require.Contains(t, servicesNote(nil)+"x", "x")
}

func TestReadForwards_PortsDuplicatesAndCap(t *testing.T) {
	p := filepath.Join(t.TempDir(), "forwards")
	for _, bad := range []string{"ssh=192.168.64.1:22", "x=192.168.64.1:0", "x=192.168.64.1:70000"} {
		require.NoError(t, os.WriteFile(p, []byte(bad+"\n"), 0o600))
		_, err := readForwards(p, "192.168.64.1")
		require.Error(t, err, bad)
	}
	require.NoError(t, os.WriteFile(p, []byte("mongo=192.168.64.1:55013\nmongo=192.168.64.1:55013\nredis=192.168.64.1:55014\n"), 0o600))
	fs, err := readForwards(p, "192.168.64.1")
	require.NoError(t, err)
	require.Len(t, fs, 2, "a service listed twice counts once")
	var many string
	for i := range 11 {
		many += "s" + string(rune('a'+i)) + "=192.168.64.1:" + strconv.Itoa(50000+i) + "\n"
	}
	require.NoError(t, os.WriteFile(p, []byte(many), 0o600))
	_, err = readForwards(p, "192.168.64.1")
	require.ErrorContains(t, err, "more than 10")
}
