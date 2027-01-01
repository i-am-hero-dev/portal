//go:build integration

package wire

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	agentmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/tenant"
)

// A second repo without a default takes the project's repo away: the reason
// says so, and setting the default repo ends it.
func TestWhyNoRepo(t *testing.T) {
	st := newStores(t)
	ctx := tenant.Set(context.Background(), "u1")
	pid := bson.NewObjectID()
	add := func(pattern, status string) {
		st.addRoute(ctx, pid, pattern, status)
	}
	setDefault := func(repo string) {
		st.setDefault(ctx, pid, repo)
	}
	why := func() string {
		text, werr := whyNoRepo(st.repos())(ctx, pid)
		require.NoError(t, werr)
		return text
	}
	assert.Empty(t, why(), "no repo at all")
	add("github.com/acme/app", "")
	assert.Empty(t, why(), "the only repo")
	add("github.com/acme/agents", "")
	assert.Contains(t, why(), "several repos")
	setDefault("acme/app")
	assert.Empty(t, why())
	setDefault("acme/gone")
	assert.Contains(t, why(), "no longer one of its repos")
	add("github.com/acme/new", agentmodel.RouteStatusPending)
	setDefault("acme/new")
	assert.Contains(t, why(), "confirmation")
}
