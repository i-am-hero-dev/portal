package hookcli

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/logmask"
)

// The hook redacts with the hub's own rule: every credential shape logmask
// knows (Google AIza keys, AWS ASIA keys among them) is gone before anything
// leaves the machine, and so are the key=value forms.
func TestRedact_EveryLogmaskShapeIsRedactedBeforeSending(t *testing.T) {
	for _, s := range logmask.ShapeSamples() {
		assert.Equal(t, "before [REDACTED] after", Redact("before "+s+" after"), s)
	}
	u, pw := logmask.URLWithPassword()
	assert.NotContains(t, Redact(u), pw)
	for _, kv := range []string{`api_key=plainvalue1`, `"token": "plainvalue1"`, `password: plainvalue1`} {
		assert.NotContains(t, Redact("x "+kv), "plainvalue1", kv)
	}
	// The event body goes through the same rule.
	assert.Equal(t, "[REDACTED]", cleanValue("anything", "api_key", 100))
}
