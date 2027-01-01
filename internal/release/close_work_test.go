package release

import (
	"testing"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
)

// A task whose commit went in with the pull request of another task is reviewed at its
// own commit or at the head, and closes with the merge.
func TestNotClosable_ACommitInThePullRequestOfAnother(t *testing.T) {
	for name, tt := range map[string]struct {
		verdicts []Verdict
		why      []string
	}{
		"ok at its commit":                    {[]Verdict{{SHA: sha("a"), OK: true, At: at(3)}}, nil},
		"ok at the head":                      {[]Verdict{{SHA: sha("b"), OK: true, At: at(3)}}, nil},
		"ok at an earlier commit of its own":  {[]Verdict{{SHA: sha("e"), OK: true, At: at(3)}}, []string{"the last commit cccccccc has no ok review"}},
		"back at the head after the ok on it": {[]Verdict{{SHA: sha("a"), OK: true, At: at(3)}, {SHA: sha("b"), At: at(4)}}, []string{"the newest review sent it back"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := closable()
			f.Verdicts = tt.verdicts
			f.Delivery.Commits = []deliverymodel.Commit{{Repo: "acme/app", SHA: sha("a"), At: at(1)}, {Repo: "acme/app", SHA: sha("c"), OnDefault: true, At: at(5)}}
			f.Delivery.PRs = []deliverymodel.PR{{Repo: "acme/app", Number: 4, State: deliverymodel.PRMerged, Branch: "hero/DEMO-2", Work: sha("a"), HeadSHA: sha("b"), MergeSHA: sha("c")}}
			assert.Equal(t, tt.why, NotClosable(f))
		})
	}
}
