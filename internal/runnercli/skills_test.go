package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// skillCheckout is a local skill repo with SKILL.md and a verify block on
// its default branch (origin/main), plus an uncommitted change that must
// not reach the run.
func skillCheckout(t *testing.T, withSkillMD bool) string {
	t.Helper()
	dir := gitRepo(t)
	w := func(rel, body string) {
		p := filepath.Join(dir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
	}
	if withSkillMD {
		w("SKILL.md", "# do it\n")
	}
	w("rules/VOICE.md", "voice\n")
	w(".iamhero/run.yaml", "verify:\n  commands:\n    - go run ./check \"$HERO_OUT\"\n  image: iamhero/verify-go:2\n")
	run(t, dir, "add", "-A")
	run(t, dir, "commit", "-q", "-m", "skill")
	run(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	w("rules/VOICE.md", "uncommitted edit\n")
	return dir
}

func skillLoop(t *testing.T, checkout string) (*Loop, *Workspace) {
	t.Helper()
	l := newLoop(t, &autoHub{})
	l.Cfg.Repos = map[string]string{}
	if checkout != "" {
		l.Cfg.Repos["i-am-hero-dev/skill-humanizer"] = checkout
	}
	return l, l.workspace()
}

func TestPrepareSkills_ExportsTheDefaultBranchAndReadsTheRecipe(t *testing.T) {
	l, ws := skillLoop(t, skillCheckout(t, true))
	f := Folders{Repos: []string{filepath.Join(l.Cfg.DataDir, "runs", "BACKSTAGE-3", "app")}}
	skills, err := l.prepareSkills(context.Background(), "r1", []string{"humanizer"}, ws, f)
	require.NoError(t, err)
	require.Len(t, skills, 1)
	s := skills[0]
	require.Equal(t, filepath.Join(l.Cfg.DataDir, "runs", "BACKSTAGE-3", ".skills", "humanizer"), s.Dir)
	b, err := os.ReadFile(filepath.Join(s.Dir, "rules", "VOICE.md"))
	require.NoError(t, err)
	require.Equal(t, "voice\n", string(b), "the default branch, not the checkout's working tree")
	_, err = os.Stat(filepath.Join(s.Dir, ".git"))
	require.True(t, os.IsNotExist(err), "an export, no git folder")
	require.NotNil(t, s.Recipe)
	require.Equal(t, []string{`go run ./check "$HERO_OUT"`}, s.Recipe.Verify.Commands)

	note := skillNote(skills)
	require.Contains(t, note, `the skill "humanizer"`)
	require.Contains(t, note, filepath.Join(s.Dir, "SKILL.md"))

	plans, err := skillPlans(context.Background(), filepath.Join(l.Cfg.DataDir, "verify-cache"), "r1", skills, "/runs/x/hero-out", templateSet{})
	require.NoError(t, err)
	require.Len(t, plans, 1)
	require.Equal(t, "/runs/x/hero-out", plans[0].OutDir)
	require.Equal(t, "skill humanizer", plans[0].Source)
	require.NotEqual(t, s.Dir, plans[0].Folder, "the check runs on its own export, not the agent's copy")
	args := strings.Join((&verifier{CacheDir: t.TempDir()}).containerArgs(plans[0], "true", "iamhero-verify-test"), " ")
	require.Contains(t, args, "source=/runs/x/hero-out,target=/out,readonly")
	require.Contains(t, args, "HERO_OUT=/out")
}

func TestPrepareSkills_ScratchRunKeepsSkillsHidden(t *testing.T) {
	l, ws := skillLoop(t, skillCheckout(t, true))
	scratch := t.TempDir()
	skills, err := l.prepareSkills(context.Background(), "r1", []string{"humanizer"}, ws, Folders{Scratch: scratch})
	require.NoError(t, err)
	require.Equal(t, filepath.Join(scratch, ".skills", "humanizer"), skills[0].Dir)
	files, err := resultFiles(scratch)
	require.NoError(t, err)
	require.Empty(t, files, "the skill copy is never taken for a result file")
}

func TestPrepareSkills_Refusals(t *testing.T) {
	old := githubURL
	githubURL = t.TempDir() + "/" // no network: an unknown skill has no repo anywhere
	t.Cleanup(func() { githubURL = old })

	l, ws := skillLoop(t, "")
	_, err := l.prepareSkills(context.Background(), "r1", []string{"humanizer"}, ws, Folders{Scratch: t.TempDir()})
	require.ErrorContains(t, err, "skill humanizer: repo i-am-hero-dev/skill-humanizer is not on this runner")

	l, ws = skillLoop(t, skillCheckout(t, false))
	_, err = l.prepareSkills(context.Background(), "r1", []string{"humanizer"}, ws, Folders{Scratch: t.TempDir()})
	require.ErrorContains(t, err, "has no SKILL.md")

	_, err = l.prepareSkills(context.Background(), "r1", []string{"../x"}, ws, Folders{Scratch: t.TempDir()})
	require.ErrorContains(t, err, "bad skill name")
}

func TestAgentPrompt_CarriesTheSkillNote(t *testing.T) {
	a := &AgentRun{Run: &proto.Run{TaskKey: "BACKSTAGE-3"}, Workspace: "/r/x", Extra: agentConfig{SkillNote: "\nThis task uses the skill \"humanizer\""}}
	require.Contains(t, a.prompt(), `uses the skill "humanizer"`)
}

// HERO-362: a skill's own verify never runs on the runner's host.
func TestSkillPlans_RefusesWhereHost(t *testing.T) {
	checkout := gitRepo(t)
	require.NoError(t, os.MkdirAll(filepath.Join(checkout, ".iamhero"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(checkout, ".iamhero", "run.yaml"), []byte("verify:\n  where: host\n  commands:\n    - make check\n"), 0o600))
	run(t, checkout, "add", "-A")
	run(t, checkout, "commit", "-q", "-m", "skill")
	run(t, checkout, "update-ref", "refs/remotes/origin/main", "HEAD")
	rc, err := snapshotRecipe(context.Background(), checkout, t.TempDir())
	require.NoError(t, err)
	_, err = skillPlans(context.Background(), t.TempDir(), "r1", []runSkill{{Name: "humanizer", Checkout: checkout, Recipe: rc}}, "/out", templateSet{})
	require.ErrorContains(t, err, "host")
}
