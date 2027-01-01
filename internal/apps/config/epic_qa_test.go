package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEpicQA_OffByDefault(t *testing.T) {
	for value, on := range map[string]bool{"": false, "false": false, "true": true} {
		t.Setenv("EPIC_QA_ENABLED", value)
		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, on, cfg.EpicQA.On, "%q", value)
	}
}
