package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/pkg/tenant"
)

type baseMoves struct {
	got []string
	err error
}

func (b *baseMoves) BaseMoved(ctx context.Context, _ bson.ObjectID, repo, sha string) error {
	b.got = append(b.got, tenant.Get(ctx)+" "+repo+" "+sha)
	return b.err
}

// GitHub sends no event for a pull request that conflicts because main moved on.
func TestPush_ToMainHasTheApprovedLookedAt(t *testing.T) {
	w := newBranchWorld(t)
	b := &baseMoves{err: errors.New("no temporal")} // push requires that the webhook does not fail
	w.svc.SetBaseMoves(b)
	w.push(ownBranch, delivery.PushCommit{SHA: sha("a"), Message: "wip"})
	assert.Empty(t, b.got)
	w.push("main", delivery.PushCommit{SHA: sha("b"), Message: "no key"})
	assert.Equal(t, []string{"u1 acme/app " + sha("b")}, b.got)
}
