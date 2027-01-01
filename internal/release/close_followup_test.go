package release

import (
	"testing"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// The pull request of a follow-up carried a commit of the task, and only it was reviewed there.
func TestNotClosable_TheOkOfTheFollowUp(t *testing.T) {
	rode := func(covering ...Verdict) *CloseFacts {
		f := merged("DEMO-1")
		f.Delivery.Commits = append(f.Delivery.Commits, deliverymodel.Commit{Repo: foreignRepo, SHA: sha("e"), Title: "fix: y (DEMO-1) (DEMO-2)", OnDefault: true, At: at(6)})
		f.Delivery.PRs = append(f.Delivery.PRs, deliverymodel.PR{Repo: foreignRepo, Number: 2, State: deliverymodel.PRMerged, Branch: "hero/DEMO-2", HeadSHA: sha("b"), MergeSHA: sha("e")})
		f.Covering = covering
		f.Lines = []taskmodel.Line{{Repo: foreignRepo, Ends: []string{sha("b"), sha("e")}, Commits: []string{sha("c"), sha("b")}, Merged: true}}
		return f
	}
	ok := func(s string, minute int) Verdict { return Verdict{SHA: sha(s), OK: true, At: at(minute)} }
	back := func(s string, minute int) Verdict { return Verdict{SHA: sha(s), At: at(minute)} }
	held := []string{"the last commit eeeeeeee has no ok review"}

	assert.Equal(t, held, NotClosable(rode()), "reviewed nowhere")
	assert.True(t, rode().AsksOthers())
	assert.Empty(t, NotClosable(rode(ok("b", 7))))
	assert.Equal(t, held, NotClosable(rode(ok("b", 7), back("b", 8))), "a later back decides")
	assert.Equal(t, held, NotClosable(rode(ok("b", 7), back("c", 8))), "a back below the head too")
	assert.Equal(t, held, NotClosable(rode(ok("b", 7), back("c", 7))), "of one moment the back wins")
	assert.Empty(t, NotClosable(rode(ok("b", 7), back("c", 8), ok("b", 9))), "a later ok answers it")

	// The task reports a commit that only the pull request has.
	reported := rode(ok("b", 7))
	reported.HandOver = handOver(6, sha("c"))
	reported.Delivery.PRs[len(reported.Delivery.PRs)-1].Commits = []string{sha("c"), sha("b")}
	assert.Empty(t, NotClosable(reported))
	reported.Covering = append(reported.Covering, back("c", 8))
	assert.NotEmpty(t, NotClosable(reported), "sent back after that ok")

	f := rode(ok("b", 7))
	f.Verdicts = append(f.Verdicts, back("c", 8), ok("a", 9))
	assert.Equal(t, held, NotClosable(f), "the task's own back below the head")
}

// The pull request was made for a commit that no list of it has: a back on it still counts.
func TestNotClosable_ABackOnTheWorkOfThePullRequest(t *testing.T) {
	f := merged("DEMO-1")
	f.Delivery.Commits = append(f.Delivery.Commits, deliverymodel.Commit{Repo: foreignRepo, SHA: sha("e"), Title: "fix: y (DEMO-1)", OnDefault: true, At: at(6)})
	f.Delivery.PRs = append(f.Delivery.PRs, deliverymodel.PR{Repo: foreignRepo, Number: 2, State: deliverymodel.PRMerged, Branch: "hero/DEMO-2", Work: sha("c"), HeadSHA: sha("b"), MergeSHA: sha("e")})
	f.Lines = []taskmodel.Line{{Repo: foreignRepo, Ends: []string{sha("b"), sha("e")}, Merged: true}}
	f.Covering = []Verdict{{SHA: sha("b"), OK: true, At: at(7)}}
	assert.Empty(t, NotClosable(f))

	f.Verdicts = append(f.Verdicts, Verdict{SHA: sha("c"), At: at(8)}, Verdict{SHA: sha("a"), OK: true, At: at(9)})
	assert.Equal(t, []string{"the last commit eeeeeeee has no ok review"}, NotClosable(f))

	f.Covering = append(f.Covering, Verdict{SHA: sha("b"), OK: true, At: at(10)})
	assert.Empty(t, NotClosable(f))
}
