package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

// The MCP handler runs on a new context; an area-limited token must keep
// its scope there, or it would see every area.
func TestCarryAuth_KeepsAreaScope(t *testing.T) {
	sc := &areascope.Scope{Areas: []string{"Work"}}
	src := areascope.With(tenant.Set(context.Background(), "u1"), sc)

	dst := carryAuth(context.Background(), src)

	assert.Same(t, sc, areascope.From(dst))
	assert.Equal(t, "u1", tenant.Get(dst))
	assert.Nil(t, areascope.From(carryAuth(context.Background(), tenant.Set(context.Background(), "u1"))))
}
