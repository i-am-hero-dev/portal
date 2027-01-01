package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFirstLive(t *testing.T) {
	assert.Zero(t, (*Delivery)(nil).FirstLive(), "a task without a record")
	d := &Delivery{Commits: []Commit{
		{SHA: full("a"), OnDefault: true, At: minute(1)},
		{SHA: full("b"), At: minute(1)}, // on a branch only
		{SHA: full("c"), OnDefault: true, Mention: true, At: minute(1)},
	}}
	assert.Zero(t, d.FirstLive(), "merged and not deployed")
	d.SetDeploy(Deploy{Env: "staging", SHA: full("a"), At: minute(2)}, map[string]bool{full("a"): true})
	assert.Zero(t, d.FirstLive(), "on staging only")
	d.marked(3, full("c"))
	assert.Zero(t, d.FirstLive(), "the work of another task that names this one")

	d.marked(4, full("a"))
	assert.Equal(t, minute(4), d.FirstLive())
	d.marked(5, full("a"))
	d.marked(6, full("d"), full("a"))
	assert.Equal(t, minute(4), d.FirstLive(), "deployed again, also with a later release")
	d.Commits = append(d.Commits, Commit{SHA: full("e"), OnDefault: true, At: minute(7)})
	assert.Equal(t, minute(4), d.FirstLive(), "more work that is not deployed yet")
	d.marked(8, full("e"))
	assert.Equal(t, minute(4), d.FirstLive(), "and deployed")

	d.DropDeploy(EnvProduction, map[string]bool{full("a"): true, full("e"): true}, minute(9))
	assert.Zero(t, d.FirstLive(), "rolled back")
	d.marked(10, full("a"))
	assert.Equal(t, minute(10), d.FirstLive(), "live since the deploy after the rollback")

	old := &Delivery{
		Commits: []Commit{{SHA: full("a"), OnDefault: true, At: minute(1)}},
		Deploys: []Deploy{{Env: "staging", At: minute(2)}, {Env: EnvProduction, At: minute(3)}},
	}
	assert.Equal(t, minute(3), old.FirstLive(), "a record from before a commit had the time of its release")
}
