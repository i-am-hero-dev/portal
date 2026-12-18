package feedback

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

func TestService_Developer(t *testing.T) {
	emails := map[string]string{"u-dev": "Dev@Example.com", "u-other": "other@example.com"}
	lookup := func(_ context.Context, id string) (string, error) {
		if e, ok := emails[id]; ok {
			return e, nil
		}
		return "", errors.New("no such user")
	}
	s := &Service{}
	assert.Empty(t, s.Developer(tenant.Set(context.Background(), "u-dev")), "not configured = nobody")

	s.SetDevelopers([]string{" dev@example.com ", ""}, lookup)
	assert.Equal(t, "dev@example.com", s.Developer(tenant.Set(context.Background(), "u-dev")), "case and spaces ignored")
	assert.Empty(t, s.Developer(tenant.Set(context.Background(), "u-other")))
	assert.Empty(t, s.Developer(tenant.Set(context.Background(), "u-missing")), "lookup error = not a developer")
	assert.Empty(t, s.Developer(context.Background()), "no tenant")

	scoped := areascope.With(tenant.Set(context.Background(), "u-dev"), &areascope.Scope{Areas: []string{"home"}})
	assert.Empty(t, s.Developer(scoped), "an area-limited caller is never a developer (HERO-351)")

	s.SetDevelopers(nil, lookup)
	assert.Empty(t, s.Developer(tenant.Set(context.Background(), "u-dev")), "empty allowlist turns it off")
}
