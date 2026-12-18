package actor_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/actor"
)

// The owner is the signed-in person of a browser request, else the maker of
// the key; with neither, the caller's fallback (the tenant, which was the
// person before shared tenants). A person wins over a key owner.
func TestOwner(t *testing.T) {
	bg := context.Background()
	assert.Empty(t, actor.Owner(bg))
	assert.Equal(t, "tenant1", actor.OwnerOr(bg, "tenant1"))
	assert.Equal(t, "key-maker", actor.Owner(actor.WithOwner(bg, "key-maker")))
	assert.Equal(t, "alice", actor.Owner(actor.WithOwner(actor.WithPerson(bg, "alice"), "key-maker")))
	assert.Equal(t, "alice", actor.OwnerOr(actor.WithPerson(bg, "alice"), "tenant1"))
	assert.Empty(t, actor.Owner(actor.WithOwner(bg, "")), "an empty owner sets nothing")
}
