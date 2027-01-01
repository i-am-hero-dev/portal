package release

import (
	"testing"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
	releasemodel "iamhero.dev/internal/release/model"
)

// squashed is a task whose pull request, with the commits a and the head b, was squashed
// into c. Its hand-over names those two and more.
func squashed(more ...string) *CloseFacts {
	f := closable()
	f.Delivery.Commits = []deliverymodel.Commit{{Repo: "acme/app", SHA: sha("c"), OnDefault: true, At: at(5)}}
	f.Delivery.PRs = []deliverymodel.PR{{Repo: "acme/app", Number: 4, State: deliverymodel.PRMerged, Branch: "hero/DEMO-A",
		HeadSHA: sha("b"), MergeSHA: sha("c"), Commits: []string{sha("a"), sha("b")}}}
	f.HandOver = handOver(2, append([]string{sha("a"), sha("b")}, more...)...)
	f.Line = &releasemodel.Line{Repo: "Acme/App", Shipped: []string{sha("d")}, Heads: []string{sha("e")}, Commits: []releasemodel.Commit{{SHA: sha("f")}}}
	return f
}

func TestNotClosable_CommitsThatNeedNoOkOfTheirOwn(t *testing.T) {
	refused := func(shas string) []string {
		return []string{"no ok review since the last hand-over names a commit of it that GitHub did not tell about: " + shas}
	}
	for name, tc := range map[string]struct {
		more   []string
		change func(*CloseFacts)
		why    []string
	}{
		"the earlier commits of the reviewed branch": {},
		"a commit of main that is live":              {more: []string{sha("d")}},
		"a commit of main, short":                    {more: []string{sha("d")[:7]}},
		"a commit main only once pointed at":         {more: []string{sha("e")}, why: refused("eeeeeeee")},
		"a commit of main listed after the ok": {
			more: []string{sha("d")}, change: func(f *CloseFacts) { f.HandOver.CreatedAt = at(9) }, why: refused("dddddddd"),
		},
		"the line of another repo": {
			more: []string{sha("d")}, change: func(f *CloseFacts) { f.Line.Repo = "acme/lib" }, why: refused("dddddddd"),
		},
		"a commit of main that waits for a deploy": {more: []string{sha("f")}},
		"the commit list is not read yet": {
			change: func(f *CloseFacts) { f.Delivery.PRs[0].Commits = nil },
			why:    refused("aaaaaaaa"),
		},
		"work pushed after the merge, or from before a forced push": {more: []string{sha("9")}, why: refused("99999999")},
		"a commit of main without a stored line": {
			more: []string{sha("d")}, change: func(f *CloseFacts) { f.Line = nil }, why: refused("dddddddd"),
		},
		"a pull request into another branch says nothing of main": {
			more: []string{sha("d")}, change: func(f *CloseFacts) { f.Delivery.PRs[0].Base = "epic" }, why: refused("dddddddd"),
		},
		"the pull request of another task covers nothing": {
			change: func(f *CloseFacts) { f.Delivery.PRs[0].Work = sha("b") }, why: refused("aaaaaaaa"),
		},
		"no reviewed pull request": {
			more: []string{sha("d")}, why: refused("aaaaaaaa, bbbbbbbb, dddddddd"),
			change: func(f *CloseFacts) { f.Delivery.PRs, f.Verdicts = nil, []Verdict{{SHA: sha("c"), OK: true, At: at(3)}} },
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := squashed(tc.more...)
			f.Verdicts = []Verdict{{SHA: sha("b"), OK: true, At: at(3)}}
			if tc.change != nil {
				tc.change(f)
			}
			assert.Equal(t, tc.why, NotClosable(f))
		})
	}
}

// Without a counting ok on the head nothing under it is covered.
func TestNotClosable_AHeadWithoutAnOkCoversNothing(t *testing.T) {
	f := squashed(sha("d"))
	f.Verdicts = []Verdict{{SHA: sha("c")[:7] + "0", OK: true, At: at(3)}}
	assert.False(t, f.covered(sha("a")))
	assert.False(t, f.covered(sha("d")))
}
