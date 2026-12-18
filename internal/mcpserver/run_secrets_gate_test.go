package mcpserver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/tenant"
)

type secretRuns struct {
	had bool
	err error
}

func (s secretRuns) RunHadSecrets(context.Context, string, string) (bool, error) { return s.had, s.err }

// HERO-290: a task created by a run that got secrets is tainted (its
// webhooks go out with ids only); the check fails closed; other tokens
// never taint.
func TestSecretTaint(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	run := tokenhandlers.WithToken(tenant.Set(context.Background(), "t"), &model.Token{RunID: "r1", TaskKey: "HERO-1", ExpiresAt: &exp})
	owner := tokenhandlers.WithToken(tenant.Set(context.Background(), "t"), &model.Token{Name: "laptop"})

	assert.False(t, (&Server{cfg: Config{SecretRuns: secretRuns{}}}).secretTaint(run))
	assert.True(t, (&Server{cfg: Config{SecretRuns: secretRuns{had: true}}}).secretTaint(run))
	assert.True(t, (&Server{cfg: Config{SecretRuns: secretRuns{err: errors.New("db down")}}}).secretTaint(run))
	assert.True(t, (&Server{}).secretTaint(run), "no checker: tainted")
	assert.False(t, (&Server{}).secretTaint(owner))
}
