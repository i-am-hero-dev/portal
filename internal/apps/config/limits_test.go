package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_RunnerLimits(t *testing.T) {
	// The loader ignores an empty value, so these two are unset whatever the shell has.
	t.Setenv("RUNNER_API_TOKEN_LIMIT", "")
	t.Setenv("RUNNER_BEAT_TOKEN_LIMIT", "")
	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, LimitsConfig{RunnerAPIToken: 3600, RunnerBeatToken: 1200}, cfg.Limits, "the defaults")

	t.Setenv("RUNNER_API_TOKEN_LIMIT", "3")
	t.Setenv("RUNNER_BEAT_TOKEN_LIMIT", "2")
	cfg, err = Load()
	require.NoError(t, err)
	assert.Equal(t, LimitsConfig{RunnerAPIToken: 3, RunnerBeatToken: 2}, cfg.Limits)

	for _, name := range []string{"RUNNER_API_TOKEN_LIMIT", "RUNNER_BEAT_TOKEN_LIMIT"} {
		for _, value := range []string{"0", "-1", "many"} {
			t.Run(name+"="+value, func(t *testing.T) {
				t.Setenv(name, value)
				_, err := Load()
				require.Error(t, err)
			})
		}
	}
}
