package temporal

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan"
)

// The history of a repo is changed after its head was pinned. A person can go on only
// from a head that is still in the branch, also when GitHub knows the one that is not.
func TestScan_AForcedPushMeanwhile(t *testing.T) {
	for name, c := range map[string]struct {
		head     string   // of site when it is pinned
		noList   error    // of the list asked after the history changed; nil = the stored commit or the pinned head is gone
		passable bool     // the pinned head is still in the branch
		next     []string // what the next scan lists after x; nil = the stored commit is gone
	}{
		"the pinned head is gone":          {head: "y", next: []string{"z"}},
		"both are gone":                    {head: "y"},
		"back behind it":                   {head: "y"},
		"no list, and it is gone":          {head: "y", noList: secscan.ErrUnreadable, next: []string{"z"}},
		"only the stored one, and a push":  {head: "y", passable: true},
		"no list, and an ordinary push":    {head: "y", noList: secscan.ErrUnreadable, passable: true, next: []string{"y", "z"}},
		"only the stored one, and no push": {head: "y", passable: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.push(shop, "b", starts)
			r.git.head(site, c.head)
			r.lists(shop, "a", "b", "b")
			r.git.commit(shop, "b", r.git.commits[sha("b")], nil, func() {
				if c.noList != nil {
					r.listFails(site, "x", c.head, c.noList)
				} else {
					r.gone(site, "x", c.head)
				}
				r.stands(site, c.head, c.passable, nil)
			})
			before := r.on("a", "x")
			r.step(before)
			r.takesFindings()
			r.moves(shop, "a", "b") // and none of site
			r.ends()
			require.Len(t, r.scan().Problems, 1)
			assert.Equal(t, c.passable, r.passable(before, 0))
			if c.next == nil {
				return
			}
			// The stored commit is there: the next scan reads the new history.
			head := c.next[len(c.next)-1]
			r.git.head(site, head)
			r.lists(site, "x", head, c.next...)
			for _, pushed := range c.next {
				r.git.commit(site, pushed, &secscan.Commit{All: true}, nil, nil)
			}
			r.step(r.on("b", "x"))
			r.takesFindings()
			r.moves(site, "x", head)
			r.ends()
			assert.Empty(t, r.scan().Problems)
		})
	}
}

// The list was read, and the history is changed while its commits are.
func TestScan_AForcedPushWhileACommitIsRead(t *testing.T) {
	for name, c := range map[string]struct {
		stands   bool // the pinned head, b, is in the branch after the history changed
		noStand  error
		passable bool
	}{
		"a sibling":        {},
		"back behind it":   {},
		"no answer":        {stands: true, noStand: errors.New("503")},
		"only a limit":     {stands: true, noStand: limit{}},
		"an ordinary push": {stands: true, passable: true},
	} {
		for kind, unread := range map[string]error{"in part": nil, "too big": secscan.ErrUnreadable, "always an error": errors.New("502")} {
			t.Run(name+", "+kind, func(t *testing.T) {
				r := newRig(t)
				r.push(shop, "b", "x")
				r.lists(shop, "a", "b", "b")
				give := &secscan.Commit{}
				if unread != nil {
					give = nil
				}
				r.git.commit(shop, "b", give, unread, func() { r.stands(shop, "b", c.stands, c.noStand) })
				before := r.on("a", "x")
				r.step(before)
				if unread == nil {
					r.takesFindings()
				}
				r.ends() // and no move of a checkpoint
				require.Len(t, r.scan().Problems, 1)
				assert.Equal(t, c.passable, r.passable(before, 0))
			})
		}
	}
}
