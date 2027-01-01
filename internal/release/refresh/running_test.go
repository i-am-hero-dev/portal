package refresh_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release"
)

// The server knows which commit of its own repo runs: a marker that names a
// later one would hide the unreviewed commits before it.
func TestDeployed_OnlyTheRunningCommitOfItsOwnRepo(t *testing.T) {
	r, gh := released()
	gh.add("a", "feat: export (DEMO-1)")
	r.running = "acme/app@" + sha("0")
	newSite(t, r).deploys("Acme/App", "0")
	got, a := reread(t, &r, gh)
	assert.Empty(t, got)
	assert.Equal(t, []string{"DEMO-1"}, a.Blocked.Tasks)

	// The builds that are refused write nothing and start nothing.
	for _, commit := range []string{"@" + sha("0"), "", "@", "@unknown", "@" + sha("a")[:8]} { // a build that does not know its commit
		r.running = "acme/app" + commit
		s := newSite(t, r)
		_, err := s.svc.Deployed(alice(), "ACME/app", sha("a"))
		require.ErrorIs(t, err, release.ErrNotRunning, commit)
		assert.Empty(t, s.started)
	}

	says(&r, ok("DEMO-1", "a"))
	r.running = "acme/app@" + sha("a") // the deploy
	newSite(t, r).deploys("acme/app", "a")

	r.running = "acme/server@" + sha("f") // it cannot see what runs of another repo
	newSite(t, r).deploys("acme/app", "0")
}
