package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runnercli"
	"iamhero.dev/internal/tasktier"
	tiermocks "iamhero.dev/internal/tasktier/mocks"
	tiersvc "iamhero.dev/internal/tasktier/service"
	"iamhero.dev/pkg/utc"
)

// Two projects of one owner, each with the tier file of its repo as it was read
// from GitHub: the executor of each is told what its own file says.
func TestAutoRun_TestsOfTheProjectsTierFile(t *testing.T) {
	e, tasks := runEnv(t)
	token := e.pairAs(t, "alice")
	sets, reads, repos := tiermocks.NewSets(t), tiermocks.NewReads(t), tiermocks.NewProjectRepos(t)
	ofAlice := inTenant("alice")
	projects := map[bson.ObjectID]bool{} // of the tasks of this test
	sets.EXPECT().Project(ofAlice, mock.MatchedBy(func(id bson.ObjectID) bool { return projects[id] })).Return(nil, tasktier.ErrNotFound)
	sets.EXPECT().User(ofAlice).Return(nil, tasktier.ErrNotFound)
	sets.EXPECT().CreateUserIfAbsent(ofAlice, tasktier.Builtin()).Return(&tasktier.UserRow{TenantID: "alice", Tiers: tasktier.Builtin()}, nil)
	tiers, err := tiersvc.New(tiersvc.Config{Sets: sets, Reads: reads, Repos: repos, RepoFiles: true, Logger: zap.NewNop()})
	require.NoError(t, err)
	lastService.SetTierNotes(tiers)

	prompt := func(key, repo, file, scope string) string {
		task := tasks.add(key)
		task.ProjectID = bson.NewObjectID()
		projects[task.ProjectID] = true
		task.Tier = &tasktier.Values{Predicted: "fix"}
		set, issues := tasktier.ParseYAML([]byte(file))
		require.Empty(t, issues)
		now := utc.Now()
		repos.EXPECT().ProjectRepo(ofAlice, task.ProjectID).Return(repo, nil)
		reads.EXPECT().Get(ofAlice, task.ProjectID).Return(&tasktier.RepoRead{
			TenantID: "alice", ProjectID: task.ProjectID, Repo: repo, State: tasktier.ReadOK, CheckedAt: now, AnsweredAt: now,
			LastValid: &tasktier.ValidRead{Repo: repo, Tiers: set, Version: set.Version(), ReadAt: now},
		}, nil)

		code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/auto", nil, "alice"))
		require.Equal(t, http.StatusOK, code, body)
		_, run := e.lease(t, token)
		require.Equal(t, key, run.TaskKey)
		require.Equal(t, scope, run.TierTests, "what the verify commands are told")
		return (&runnercli.AgentRun{Run: &run, Workspace: "/w"}).Prompt()
	}

	shop := prompt("SHOP-1", "acme/shop", "tiers:\n  - name: fix\n    tests: npm test -- --changed 'cart  page'\n  - name: api\n    paths: [\"api/**\"]\n    tests: npm run test:all\n", tasktier.TestsCommand)
	require.Contains(t, shop, "Before the hand-over run `npm test -- --changed 'cart  page'`")
	require.Contains(t, shop, "The full suite is the project's CI")

	silent := prompt("NOTES-1", "acme/notes", "tiers:\n  - name: fix\n  - name: api\n    paths: [\"api/**\"]\n", tasktier.TestsByProject)
	require.Contains(t, silent, "Task tier: predicted fix")
	require.NotContains(t, silent, "npm")
	require.NotContains(t, silent, "hand-over run")
	require.NotContains(t, silent, "suite")

	docs := prompt("PAGES-1", "acme/pages", "tiers:\n  - name: fix\n    tests: \"\"\n", tasktier.TestsNone)
	require.Contains(t, docs, "This tier needs no tests before the hand-over")
}
