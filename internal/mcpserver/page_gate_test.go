package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A run token may remove a page of its own task, never a public page.
func TestDeletePage_RunGate(t *testing.T) {
	exp := utc.Now().Add(time.Hour)
	run := tokenhandlers.WithToken(tenant.Set(context.Background(), "t"), &tokenmodel.Token{RunID: "r1", TaskKey: "DEMO-1", ExpiresAt: &exp})
	parentOf := func(context.Context, string) (string, string, error) { return "", "DEMO", nil }
	require.NoError(t, runGate(run, "delete_page", DeletePageIn{TaskKey: "DEMO-1", PageID: "x"}, parentOf))
	assert.Error(t, runGate(run, "delete_page", DeletePageIn{PageID: "x", Confirm: true}, parentOf))
	assert.Error(t, runGate(run, "list_public_pages", struct{}{}, parentOf))
}
