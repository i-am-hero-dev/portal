package runnercli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func dirWith(t *testing.T, files ...string) string {
	t.Helper()
	d := t.TempDir()
	for _, f := range files {
		require.NoError(t, os.WriteFile(filepath.Join(d, f), []byte("x"), 0o600))
	}
	return d
}

func recipeYAML(t *testing.T, src string) *Recipe {
	t.Helper()
	var rc Recipe
	require.NoError(t, yaml.Unmarshal([]byte(src), &rc))
	return &rc
}

// S7 of HERO-285: a template by stack, a template plus own commands, and a
// container image of the repo's choice.
func TestPlanVerify(t *testing.T) {
	p, err := planVerify(nil, dirWith(t, "go.mod"), builtinSet())
	require.NoError(t, err)
	assert.Equal(t, "go", p.Template)
	assert.Equal(t, "template go@v1 (go.mod, shared, built-in)", p.Label())
	assert.Equal(t, WhereContainer, p.Where)
	assert.Equal(t, "iamhero/verify-go:3", p.Image)
	assert.Equal(t, defaultMaxTries, p.MaxTries)

	rc := recipeYAML(t, "verify:\n  template: go\n  generate: [templ generate]\n  commands: [make lint]\n  max_tries: 3\n")
	p, err = planVerify(rc, dirWith(t), builtinSet())
	require.NoError(t, err)
	assert.Equal(t, []string{"go build ./...", "go vet ./...", "go test -short -count=1 ./...", "make lint"}, p.Commands)
	assert.Equal(t, []string{"templ generate"}, p.Generate)
	assert.Equal(t, 3, p.MaxTries)

	rc = recipeYAML(t, "verify:\n  where: container\n  image: example/img:2\n  commands: [make check]\n")
	p, err = planVerify(rc, dirWith(t, "go.mod"), builtinSet())
	require.NoError(t, err)
	assert.Equal(t, "", p.Template, "an explicit verify block does not add the stack template")
	assert.Equal(t, "example/img:2", p.Image)
	assert.Equal(t, []string{"make check"}, p.Commands)

	rc = recipeYAML(t, "verify:\n  where: host\n  commands: [make test]\n")
	p, err = planVerify(rc, dirWith(t), builtinSet())
	require.NoError(t, err)
	assert.Equal(t, WhereHost, p.Where)
}

func TestPlanVerify_NothingOrRefused(t *testing.T) {
	p, err := planVerify(nil, dirWith(t, "README.md"), builtinSet())
	require.NoError(t, err)
	assert.Nil(t, p, "unknown stack, no recipe: nothing to verify")

	p, err = planVerify(recipeYAML(t, "verify:\n  template: none\n"), dirWith(t, "go.mod"), builtinSet())
	require.NoError(t, err)
	assert.Nil(t, p)

	_, err = planVerify(recipeYAML(t, "verify:\n  template: rust\n"), dirWith(t), builtinSet())
	require.ErrorContains(t, err, "unknown template")

	_, err = planVerify(recipeYAML(t, "verify:\n  where: moon\n  commands: [x]\n"), dirWith(t), builtinSet())
	require.ErrorContains(t, err, "where must be")

	_, err = planVerify(recipeYAML(t, "verify:\n  commands: [x]\n"), dirWith(t), builtinSet())
	require.ErrorContains(t, err, "needs an image")
}

// S5: every command, its exit code and output reach the run log; a red
// command's output is what the agent gets back.
func TestVerifier_LogsAndReports(t *testing.T) {
	var log strings.Builder
	v := &verifier{
		Out: func(s string) { log.WriteString(s) },
		exec: func(_ context.Context, _ *VerifyPlan, c string) (string, int, error) {
			if c == "make lint" {
				return "a.go:1:1: bad (gocritic)\n1 issues:\n", 1, nil
			}
			return "ok\n", 0, nil
		},
	}
	p := &VerifyPlan{Folder: "/r/app", Template: "go", Version: 1, Source: "go.mod", Where: WhereContainer, Commands: []string{"go build ./...", "make lint"}}
	res, err := v.run(context.Background(), p)
	require.NoError(t, err)
	assert.False(t, res.Pass)
	assert.Equal(t, 1, res.Errors)
	assert.Contains(t, res.Report, "$ make lint (exit 1)")
	assert.NotContains(t, res.Report, "go build")
	out := log.String()
	assert.Contains(t, out, "verify app: template go@v1 (go.mod), container")
	assert.Contains(t, out, "$ go build ./...\nok\n[exit 0]")
	assert.Contains(t, out, "$ make lint\n")
	assert.Contains(t, out, "[exit 1]")
}

// Generate's changes are committed by the runner before the checks, after
// the clone's .git is made safe; the agent's own uncommitted work is not
// swept into that commit (HERO-285 review).
func TestVerifier_CommitsOnlyGenerated(t *testing.T) {
	t.Parallel()
	checkout := gitRepo(t)
	d := filepath.Join(t.TempDir(), "clone")
	cmd := exec.Command("git", "clone", "-q", checkout, d)
	require.NoError(t, cmd.Run())
	// What the agent left: an uncommitted file and a planted git filter.
	require.NoError(t, os.WriteFile(filepath.Join(d, "agent_wip.go"), []byte("package x\n"), 0o600))
	cfg, err := os.OpenFile(filepath.Join(d, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = cfg.WriteString("[core]\n\tworktree = /\n")
	require.NoError(t, err)
	require.NoError(t, cfg.Close())

	v := &verifier{exec: func(_ context.Context, p *VerifyPlan, c string) (string, int, error) {
		if c == "gen" {
			return "", 0, os.WriteFile(filepath.Join(p.Folder, "x_templ.go"), []byte("package x\n"), 0o600) //nolint:gosec // test folder
		}
		return "", 0, nil
	}}
	res, err := v.run(context.Background(), &VerifyPlan{Folder: d, Checkout: checkout, Where: WhereHost, Generate: []string{"gen"}, Commands: []string{"check"}})
	require.NoError(t, err)
	assert.True(t, res.Pass)
	files, err := Git(context.Background(), d, "show", "--name-only", "--format=%s", "HEAD")
	require.NoError(t, err)
	assert.Equal(t, "chore: regenerate (iamhero verify)\n\nx_templ.go", files)
	st, err := Git(context.Background(), d, "status", "--porcelain")
	require.NoError(t, err)
	assert.Equal(t, "?? agent_wip.go", st, "the agent's file stays uncommitted")

	_, err = (&verifier{}).run(context.Background(), &VerifyPlan{Folder: d, Where: WhereHost, Generate: []string{"gen"}})
	require.ErrorContains(t, err, "needs a clone")
}

// S8: the verify commands come from the default branch; an agent that
// drops `make lint` from run.yaml on its own branch still gets it run.
func TestVerify_RecipeComesFromTheDefaultBranch(t *testing.T) {
	t.Parallel()
	repo := gitRepo(t)
	dir := filepath.Join(repo, RecipeDir)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	write := func(body string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "run.yaml"), []byte(body), 0o600)) //nolint:gosec // test folder
		run(t, repo, "add", RecipeDir)
		run(t, repo, "commit", "-q", "-m", "recipe")
	}
	write("verify:\n  where: host\n  commands: [make lint]\n")
	run(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	write("verify:\n  where: host\n  commands: ['true']\n") // the agent's branch

	rc, err := snapshotRecipe(context.Background(), repo, t.TempDir())
	require.NoError(t, err)
	p, err := planVerify(rc, repo, builtinSet())
	require.NoError(t, err)
	assert.Equal(t, []string{"make lint"}, p.Commands)
}

// HERO-286: a template: tag replaces run.yaml's commands but keeps its
// protect list; without a tag the recipe is used as is.
func TestPlanVerify_TagTemplateWins(t *testing.T) {
	rc := recipeYAML(t, "verify:\n  commands: [make lint]\n  protect: [.golangci.yml]\n  max_tries: 3\n")
	p, err := planVerify(withTagTemplate(rc, "go"), dirWith(t), builtinSet())
	require.NoError(t, err)
	assert.Equal(t, "go", p.Template)
	assert.NotContains(t, p.Commands, "make lint")
	assert.Equal(t, []string{".golangci.yml"}, p.Protect)
	assert.Equal(t, 3, p.MaxTries)
	assert.Same(t, rc, withTagTemplate(rc, ""))

	_, err = planVerify(withTagTemplate(nil, "nope"), dirWith(t), builtinSet())
	require.ErrorContains(t, err, "unknown template")
}

func TestCheckTagStack(t *testing.T) {
	require.NoError(t, checkTagStack("go", dirWith(t, "go.mod")))
	require.NoError(t, checkTagStack("my-own", dirWith(t)))
	require.ErrorContains(t, checkTagStack("python", dirWith(t, "go.mod")), "looks like go (go.mod)")
	require.ErrorContains(t, checkTagStack("node", dirWith(t)), "expects package.json")
}
