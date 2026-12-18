package runnercli

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/runner/proto"
)

func TestParseMemUsage(t *testing.T) {
	for in, want := range map[string]int64{
		"1.5GiB / 2.93GiB":   3 << 29,
		"512.5MiB / 2.93GiB": 1025 << 19,
		"12KiB / 1GiB":       12 << 10,
		"0B / 0B":            0,
	} {
		got, ok := parseMemUsage(in)
		require.True(t, ok, in)
		require.Equal(t, want, got, in)
	}
	_, ok := parseMemUsage("--")
	require.False(t, ok)
}

// The peak of the samples is logged once, when the run ends.
func TestAgentRun_WatchMemPeakLogsThePeak(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	a := &AgentRun{Run: &proto.Run{ID: runA, TaskKey: "HERO-1"}, Runtime: SandboxDocker, Log: zap.New(core)}
	samples := []int64{100 << 20, 900 << 20, 300 << 20}
	done := make(chan struct{})
	var once sync.Once
	n := 0
	// The ticker may fire again before the watcher sees done: close once.
	sample := func(context.Context, string) (int64, bool) {
		if n == len(samples) {
			once.Do(func() { close(done) })
			return 0, false
		}
		n++
		return samples[n-1], true
	}
	a.watchMemPeakEvery(done, sample, 1)
	e := logs.FilterMessage("agent box memory").All()
	require.Len(t, e, 1)
	require.Equal(t, int64(900), e[0].ContextMap()["peakMB"])
}
