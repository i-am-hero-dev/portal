package refresh_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
	taskmodel "iamhero.dev/internal/task/model"
)

const runnerList = "not_in_deploy:\n  runner: [internal/cli/]\n"

func codexBack(key, letter string) *taskmodel.Comment {
	c := back(key, letter)
	c.AuthorID = "agent:k1#codex-1"
	return c
}

// runnerStep has the reviewed commits a and c, and between them b, of files, which
// was sent back.
func runnerStep(files ...string) (records, *mainBranch) {
	r, gh := released(ok("DEMO-1", "c"), codexBack("DEMO-2", "b"))
	gh.files = map[string][]string{sha("a"): {"main.go"}, sha("b"): files, sha("c"): {"main.go"}}
	gh.cut = map[string]bool{}
	gh.add("a", "feat: one (DEMO-1)")
	gh.add("b", "fix: the runner (DEMO-2)")
	gh.add("c", "feat: more of one (DEMO-1)")
	return r, gh
}

func (f *mainBranch) says(production, head string) {
	f.lists = map[string]string{}
	if production != "" {
		f.lists[sha("0")] = production
	}
	if head != "" {
		f.lists[sha("c")] = head
	}
}

func TestRelease_ACommitOfTheRunnerDoesNotHoldTheHub(t *testing.T) {
	other := "not_in_deploy:\n  ci: [internal/cli/, tests/]\n"
	for name, tc := range map[string]struct {
		files            []string
		production, head string
		cut              bool
		candidate, only  string
	}{
		"runner only":                {files: []string{"internal/cli/a.go"}, production: runnerList, head: runnerList, candidate: "c", only: "runner"},
		"runner and docs":            {files: []string{"docs/a.md", "internal/cli/a.go"}, production: runnerList, head: runnerList, candidate: "c", only: "runner"},
		"a package of the hub":       {files: []string{"internal/shop/a.go"}, production: runnerList, head: runnerList},
		"moved out of the runner":    {files: []string{"internal/cli/a.go", "internal/shop/a.go"}, production: runnerList, head: runnerList},
		"GitHub cut the files":       {files: []string{"internal/cli/a.go"}, production: runnerList, head: runnerList, cut: true},
		"no list":                    {files: []string{"internal/cli/a.go"}},
		"the list is new":            {files: []string{"internal/cli/a.go"}, head: runnerList},
		"the list is gone":           {files: []string{"internal/cli/a.go"}, production: runnerList},
		"the path moved in the list": {files: []string{"internal/cli/a.go"}, production: runnerList, head: other},
		"the new list is broken":     {files: []string{"internal/cli/a.go"}, production: runnerList, head: "not_in_deploy: x"},
		"the old list is broken":     {files: []string{"internal/cli/a.go"}, production: "x: 1", head: runnerList},
	} {
		t.Run(name, func(t *testing.T) {
			r, gh := runnerStep(tc.files...)
			gh.cut[sha("b")] = tc.cut
			gh.says(tc.production, tc.head)
			got, a := reread(t, &r, gh)
			assert.Equal(t, tc.only, r.line.Commits[1].NotInDeploy)
			assert.Equal(t, tc.candidate, got)
			if tc.candidate == "" {
				assert.Equal(t, sha("b"), a.Blocked.Commit.SHA)
			}
			asked := len(gh.asked)
			reread(t, &r, gh)
			assert.Len(t, gh.asked, asked, "the files are asked for once")
		})
	}
}

// With the list of this repo a back on what only the nightly browser tests or the runner use
// does not hold the hub, and one on a script of the deploy does.
func TestRelease_TheListOfThisRepo(t *testing.T) {
	require.Equal(t, ".iamhero/release.yaml", model.DeployPathsFile, "the check of a pull request finds this test by the path")
	body, err := os.ReadFile("../../../" + model.DeployPathsFile)
	require.NoError(t, err)
	for file, only := range map[string]string{
		"scripts/ci-browser-status.sh":        "ci",
		"scripts/browser-tests.sh":            "", // main-tests runs it too
		".github/workflows/browser-tests.yml": "ci",
		"internal/runnercli/runner.go":        "runner",
		"scripts/deploy.sh":                   "",
		".github/workflows/main-tests.yml":    "",
		"internal/release/judge.go":           "",
	} {
		t.Run(file, func(t *testing.T) {
			r, gh := runnerStep(file)
			gh.says(string(body), string(body))
			got, a := reread(t, &r, gh)
			assert.Equal(t, only, r.line.Commits[1].NotInDeploy)
			if only == "" {
				assert.Empty(t, got)
				assert.Equal(t, sha("b"), a.Blocked.Commit.SHA)
				return
			}
			assert.Equal(t, "c", got)
		})
	}
}

// The stored answer goes with the list it was given by.
func TestRelease_TheListOfWhatIsNotDeployedChanges(t *testing.T) {
	r, gh := runnerStep("internal/cli/a.go")
	gh.says("", "") // as before there was a list
	got, _ := reread(t, &r, gh)
	assert.Empty(t, got)
	gh.says(runnerList, runnerList)
	got, _ = reread(t, &r, gh)
	assert.Equal(t, "c", got)

	// A failed read stores only its problem, so the last answer stays.
	gh.noList = errors.New("github is down")
	s, saved := readStep(t, r, gh)
	s.lines.EXPECT().SaveProblem(mock.Anything, project, mock.Anything).Return(nil).Once()
	require.Error(t, s.activity(gh.github(t), demoProjects(t)).Read(context.Background(), "acme/app"))
	assert.Nil(t, saved())
	gh.noList = nil

	gh.says(runnerList, "not_in_deploy: {}")
	gh.noFile = errors.New("github is down")
	got, _ = reread(t, &r, gh)
	assert.Empty(t, got, "a path that was taken off counts at once")
	gh.noFile = nil
	gh.says(runnerList, runnerList)
	gh.noFile = errors.New("github is down")
	got, _ = reread(t, &r, gh)
	assert.Empty(t, got, "not read by this list yet")
	gh.noFile = nil
	got, _ = reread(t, &r, gh)
	assert.Equal(t, "c", got)
	assert.Equal(t, model.DeployPathsID([]model.DeployPath{{Part: "runner", Path: "internal/cli/"}}), r.line.Commits[1].DeployPaths)
}
