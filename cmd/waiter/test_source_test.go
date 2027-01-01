package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
)

// Without the train or the GitHub App nobody plans tests, so the hand-out waits for none.
func TestWaiterTestSource_NobodyPlansTests(t *testing.T) {
	off, noApp := &config.Config{}, &config.Config{}
	off.GitHubApp.AppID, off.GitHubApp.PrivateKeyB64 = "1", "key"
	noApp.TestTrain.On = true
	for name, cfg := range map[string]*config.Config{"the train is off": off, "no GitHub App": noApp} {
		source, err := waiterTestSource(cfg, nil, nil, zap.NewNop())

		require.NoError(t, err, name)
		assert.Nil(t, source, name)
	}
}
