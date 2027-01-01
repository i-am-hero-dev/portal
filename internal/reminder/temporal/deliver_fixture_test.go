package temporal

import (
	"context"

	"github.com/stretchr/testify/mock"

	"iamhero.dev/pkg/tenant"
)

// inTenant matches a context of this tenant.
func inTenant(id string) any {
	return mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == id })
}
