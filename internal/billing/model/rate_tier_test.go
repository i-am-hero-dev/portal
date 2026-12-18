package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/errx"
)

func TestRateTier_RPMAndNormalize(t *testing.T) {
	tests := []struct {
		in   RateTier
		rpm  int
		norm RateTier
	}{
		{RateSimple, 300, RateSimple},
		{RateAdvanced, 1200, RateAdvanced},
		{"", 300, RateSimple},
		{"turbo", 300, RateSimple},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.rpm, tt.in.RPM(), string(tt.in))
		assert.Equal(t, tt.norm, tt.in.Normalize(), string(tt.in))
	}
}

func TestParseRateTier(t *testing.T) {
	for _, ok := range []string{"simple", "advanced"} {
		got, err := ParseRateTier(ok)
		require.NoError(t, err)
		assert.Equal(t, RateTier(ok), got)
	}
	for _, bad := range []string{"", "turbo", "Advanced", " simple"} {
		_, err := ParseRateTier(bad)
		require.Error(t, err, bad)
		assert.Equal(t, 422, errx.HTTPStatus(err), bad)
	}
}
