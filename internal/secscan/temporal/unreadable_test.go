package temporal

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan"
)

func TestScan_WhatCannotBeRead(t *testing.T) {
	big := []secscan.File{{Path: "big.json", Added: 90000}}
	for name, c := range map[string]struct {
		commit   *secscan.Commit
		err      error
		passable bool
	}{
		"no patch":             {commit: &secscan.Commit{All: true, Files: big}, passable: true},
		"a part of a patch":    {commit: &secscan.Commit{All: true, Files: []secscan.File{{Path: "a", Patch: "@@ -0,0 +1,2 @@\n+x", Added: 2}}}, passable: true},
		"too many files":       {commit: &secscan.Commit{}, passable: true},
		"too big to fetch":     {err: secscan.ErrUnreadable, passable: true},
		"always an error":      {err: errors.New("503"), passable: true},
		"a limit all the time": {err: limit{}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.push(shop, "b", "x")
			r.push(shop, "c", starts)
			r.push(site, "y", starts)
			if c.err != nil {
				r.git.commit(shop, "b", nil, c.err, nil)
			} else {
				*r.git.commits[sha("b")] = *c.commit
			}
			r.lists(shop, "a", "c", "b", "c")
			r.lists(site, "x", "y", "y")
			r.stands(shop, "c", true, nil)
			before := r.on("a", "x")
			r.step(before)
			r.takesFindings()
			r.moves(site, "x", "y") // the other repo goes on; no move of shop
			r.ends()
			res := r.scan()
			if c.err != nil && c.passable {
				assert.Equal(t, 2, res.Commits, "without the one that was not given")
			}
			require.Len(t, res.Problems, 1)
			assert.Equal(t, c.passable, r.passable(before, 0))
			if !c.passable {
				return
			}
			assert.Equal(t, []string{"c exec c.go", "y exec y.go"}, r.found(), "the commits that can be read are")
			// What a person passes: TestMongo_PassOnlyWhatTheLastScanCouldNotRead.
			assert.Equal(t, []string{sha("a"), sha("c")}, []string{res.Problems[0].From, res.Problems[0].Head})
			r.step(r.on("c", "y"))
			r.ends()
			assert.Empty(t, r.scan().Problems)
		})
	}
}

func TestScan_TheListOfNewCommitsCannotBeRead(t *testing.T) {
	for err, passable := range map[error]bool{secscan.ErrUnreadable: true, errors.New("500"): true, limit{}: false} {
		r := newRig(t)
		r.push(shop, "b", starts)
		r.push(site, "y", starts)
		r.listFails(shop, "a", "b", err)
		r.lists(site, "x", "y", "y")
		r.stands(shop, "b", true, nil)
		before := r.on("a", "x")
		r.step(before)
		r.takesFindings()
		r.moves(site, "x", "y")
		r.ends()
		require.Len(t, r.scan().Problems, 1, err)
		assert.Equal(t, passable, r.passable(before, 0), err)
	}
}

// limit is GitHub that says to wait an hour.
type limit struct{}

func (limit) Error() string             { return "rate limit" }
func (limit) RetryAfter() time.Duration { return time.Hour }

// A scan that waits too long ends by itself and says so: Temporal would end it without
// a trace, and the page would go on showing the scan before.
func TestScan_ThatTakesTooLong(t *testing.T) {
	r := newRig(t)
	for repo, c := range map[string]string{shop: "b", site: "c"} {
		r.push(repo, c, starts)
		r.git.commit(repo, c, nil, limit{}, nil)
		r.stands(repo, c, true, nil)
	}
	r.lists(shop, "a", "b", "b")
	r.lists(site, "x", "c", "c")
	r.step(r.on("a", "x"))
	r.ends() // and no move of a checkpoint
	require.Len(t, r.scan().Problems, 2)
	assert.Greater(t, r.took, 6*time.Hour, "it did wait")
	assert.Less(t, r.took, scanTime)
}
