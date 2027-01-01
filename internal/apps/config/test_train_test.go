package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTestTrain_OffByDefault(t *testing.T) {
	for value, on := range map[string]bool{"": false, "false": false, "true": true} {
		t.Setenv("TEST_TRAIN_ENABLED", value)
		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, on, cfg.TestTrain.On, "%q", value)
	}
}
