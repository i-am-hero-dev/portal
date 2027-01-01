package release

import (
	"testing"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
)

// The pull request of the task went into the branch of another one, and d is what the
// merge of that branch made: the ok on the task's own last commit closes it.
func TestNotClosable_LandedWithAnotherPullRequest(t *testing.T) {
	const repo = "acme/app"
	facts := func(verdicts ...Verdict) *CloseFacts {
		f := closable()
		f.Verdicts = verdicts
		f.Delivery.Commits = []deliverymodel.Commit{{Repo: repo, SHA: sha("b"), At: at(2)}, {Repo: repo, SHA: sha("d"), OnDefault: true, At: at(6)}}
		f.Delivery.PRs = []deliverymodel.PR{
			{Repo: repo, Number: 2, Base: "hero/DEMO-2", State: deliverymodel.PRMerged, HeadSHA: sha("a"), MergeSHA: sha("b"), LandedSHA: sha("d"), At: at(2)},
			{Repo: repo, Number: 1, Base: "hero/DEMO-2", State: deliverymodel.PRMerged, HeadSHA: sha("e"), MergeSHA: sha("f"), LandedSHA: sha("d"), At: at(1)},
		}
		return f
	}
	assert.Empty(t, NotClosable(facts(Verdict{SHA: sha("a"), OK: true, At: at(3)})))
	assert.NotEmpty(t, NotClosable(facts(Verdict{SHA: sha("e"), OK: true, At: at(3)})), "an ok on the earlier one of two")
	assert.NotEmpty(t, NotClosable(facts(Verdict{SHA: sha("a"), At: at(3)})), "it was sent back")

	f := facts(Verdict{SHA: sha("a"), OK: true, At: at(3)})
	f.Delivery.PRs = append(f.Delivery.PRs, deliverymodel.PR{Repo: repo, Number: 3, State: deliverymodel.PRMerged, HeadSHA: sha("c"), MergeSHA: sha("d"), At: at(6)})
	assert.NotEmpty(t, NotClosable(f), "the branch was the task's own: its last commit needs the ok")
}
