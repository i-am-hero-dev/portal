package mcpserver_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// secretRuns says of every run whether it had secrets.
func secretRuns(t *testing.T, had bool, err error) *mocks.SecretRunChecker {
	m := mocks.NewSecretRunChecker(t)
	m.EXPECT().RunHadSecrets(mock.Anything, mock.Anything, mock.Anything).Return(had, err).Maybe()
	return m
}

// A task created by a run that got secrets is tainted (its
// webhooks go out with ids only); the check fails closed; other tokens
// never taint.
func TestSecretTaint(t *testing.T) {
	exp := utc.Now().Add(time.Hour)
	run := tokenhandlers.WithToken(tenant.Set(context.Background(), "t"), &model.Token{RunID: "r1", TaskKey: "HERO-1", ExpiresAt: &exp})
	owner := tokenhandlers.WithToken(tenant.Set(context.Background(), "t"), &model.Token{Name: "laptop"})

	taint := func(cfg mcpserver.Config, ctx context.Context) bool {
		return mcpserver.SecretTaint(mcpserver.Bare(&cfg), ctx)
	}
	assert.False(t, taint(mcpserver.Config{SecretRuns: secretRuns(t, false, nil)}, run))
	assert.True(t, taint(mcpserver.Config{SecretRuns: secretRuns(t, true, nil)}, run))
	assert.True(t, taint(mcpserver.Config{SecretRuns: secretRuns(t, false, errors.New("db down"))}, run))
	assert.True(t, taint(mcpserver.Config{}, run), "no checker: tainted")
	assert.False(t, taint(mcpserver.Config{}, owner))
}
