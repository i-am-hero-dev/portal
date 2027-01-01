package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

type ciReads struct{ asked []string }

func (r *ciReads) Read(_ context.Context, _ bson.ObjectID, repo, sha string) error {
	r.asked = append(r.asked, repo+" "+sha[:1])
	return errors.New("no Temporal")
}

// The event starts a read only when it can be a result of the head, open or merged, and a
// failure to start it does not fail the webhook.
func TestCheckRun_StartsTheReadOfTheResult(t *testing.T) {
	for name, tc := range map[string]struct {
		conclusion, commit, state string
		app                       int64
		reads                     int
	}{
		"it passed":             {"success", "a", "opened", GitHubActionsAppID, 1},
		"it failed":             {"failure", "a", "opened", GitHubActionsAppID, 1},
		"after the merge":       {"success", "a", "merged", GitHubActionsAppID, 1},
		"it was cancelled":      {"cancelled", "a", "opened", GitHubActionsAppID, 0},
		"it was skipped":        {"skipped", "a", "opened", GitHubActionsAppID, 0},
		"an app nobody trusts":  {"success", "a", "opened", 7, 0},
		"a commit that is gone": {"success", "0", "opened", GitHubActionsAppID, 0},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBranchWorld(t)
			reads := &ciReads{}
			w.svc.SetCIResults(reads)
			w.push(ownBranch, delivery.PushCommit{SHA: sha("0"), Message: "wip"})
			w.push(ownBranch, delivery.PushCommit{SHA: sha("a"), Message: "wip"})
			w.own(3, "opened", "", "a")
			if tc.state == "merged" {
				d := w.rec("DEMO-1")
				d.PRs[0].State = model.PRMerged
				require.NoError(t, w.store.Save(tenant.Set(t.Context(), "u1"), d))
			}
			require.NoError(t, w.svc.CheckRun(t.Context(), delivery.CheckRun{
				Installation: heroInstall, Repo: "acme/app", Name: "build", SHA: sha(tc.commit), Conclusion: tc.conclusion, AppID: tc.app,
			}))
			assert.Len(t, reads.asked, tc.reads)
			assert.Equal(t, tc.reads == 1, w.rec("DEMO-1").PRs[0].CIDue != nil, "the record says what is still to be read")
		})
	}
}
