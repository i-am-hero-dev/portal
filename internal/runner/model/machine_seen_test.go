package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// A session's X-Machine label is the short hostname; the runner is found by
// its name or the short form of its host, whatever the case.
func TestSeenByMachine_KeysByNameAndShortHost(t *testing.T) {
	now := utc.Now()
	old, recent, revoked := now.Add(-time.Hour), now.Add(-time.Minute), now
	runners := []*model.Runner{
		{Name: "Laptop", Host: "laptop.local", LastSeenAt: &old},
		{Name: "laptop", Host: "laptop.lan", LastSeenAt: &recent},
		{Name: "desk", Host: "desk.example", LastSeenAt: &revoked, RevokedAt: &revoked},
		{Name: "never", Host: "never"},
	}
	got := model.SeenByMachine(runners)
	assert.Equal(t, map[string]time.Time{"laptop": recent}, got, "newest runner wins; revoked and never-seen are left out")
}
