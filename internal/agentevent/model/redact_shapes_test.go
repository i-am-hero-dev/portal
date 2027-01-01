package model

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/logmask"
)

// The hub's redaction is the same rule as the hook's: every logmask shape.
func TestRedact_EveryLogmaskShape(t *testing.T) {
	for _, s := range logmask.ShapeSamples() {
		assert.Equal(t, "before "+Redacted+" after", Redact("before "+s+" after"), s)
	}
}
