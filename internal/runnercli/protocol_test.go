package runnercli

import (
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

func TestProtocolCheck(t *testing.T) {
	tests := []struct {
		name        string
		runner, hub int
		level       string
		detail      string
	}{
		{"same", 2, 2, model.CheckOK, "speak protocol 2"},
		{"runner older: warn with the fix", 1, 2, model.CheckWarn, "speaks protocol 1, the hub expects 2"},
		{"runner newer", 3, 2, model.CheckOK, "newer than the hub's 2"},
		{"an older hub says nothing", 1, 0, model.CheckOK, "does not report"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := ProtocolCheck(tt.runner, tt.hub)
			require.Equal(t, tt.level, c.Level)
			require.Contains(t, c.Detail, tt.detail)
			if tt.level == model.CheckWarn {
				require.Contains(t, c.Fix, "iamhero runner install")
			}
		})
	}
}
