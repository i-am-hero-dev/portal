package testutil

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/utc"
)

// A requeued run can be leased again right away; revoking "up to the requeue
// moment" must leave the new runner's fresh token alive (HERO-180 review).
func TestRevokeRun_LeavesTokensIssuedLater(t *testing.T) {
	now := utc.Now()
	old := &model.Token{TenantID: "t1", RunID: "r1", CreatedAt: now.Add(-time.Minute)}
	fresh := &model.Token{TenantID: "t1", RunID: "r1", CreatedAt: now.Add(time.Second)}
	m := &MemStore{Tokens: map[bson.ObjectID]*model.Token{bson.NewObjectID(): old, bson.NewObjectID(): fresh}}
	require.NoError(t, m.RevokeRun(context.Background(), "t1", "r1", now))
	assert.NotNil(t, old.RevokedAt)
	assert.Nil(t, fresh.RevokedAt)
}
