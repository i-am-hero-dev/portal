package runnercli

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/sealbox"
)

// keyEnv points the runner key at a temp file, never the developer's.
func keyEnv(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "keys", "runner.key")
	t.Setenv("IAMHERO_RUNNER_KEY_FILE", p)
	return p
}

// sealFor seals value for this runner's key, as the hub does.
func sealFor(t *testing.T, value string) string {
	t.Helper()
	b64, err := PublicKey()
	require.NoError(t, err)
	pub, err := sealbox.DecodeKey(b64)
	require.NoError(t, err)
	blob, err := sealbox.Seal(pub, []byte(value))
	require.NoError(t, err)
	return base64.StdEncoding.EncodeToString(blob)
}

func needing(names ...string) []*Recipe { return []*Recipe{{Needs: names, Repo: "tggo/x"}} }

func TestKey_IsMadeOnceWith0600AndTheSamePublicKeyEachTime(t *testing.T) {
	path := keyEnv(t)
	a, err := PublicKey()
	require.NoError(t, err)
	b, err := PublicKey()
	require.NoError(t, err)
	require.Equal(t, a, b)
	st, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), st.Mode().Perm())
}

func TestKey_ReadableByOthersIsRefused(t *testing.T) {
	path := keyEnv(t)
	_, err := PublicKey()
	require.NoError(t, err)
	require.NoError(t, os.Chmod(path, 0o644)) //nolint:gosec // the test makes it too open on purpose
	_, err = PublicKey()
	require.ErrorContains(t, err, "readable by others")
}

func TestOpenSecrets_RoundTripAndOnlyWhatIsNeeded(t *testing.T) {
	keyEnv(t)
	r := &proto.Run{Secrets: map[string]string{
		"STRIPE_TEST_KEY": sealFor(t, "sk_test_abc"),
		"OTHER":           sealFor(t, "not needed"),
	}}
	vals, err := openSecrets(r, needing("STRIPE_TEST_KEY"))
	require.NoError(t, err)
	require.Equal(t, map[string]string{"STRIPE_TEST_KEY": "sk_test_abc"}, vals)
	require.Equal(t, []string{"STRIPE_TEST_KEY=sk_test_abc"}, secretEnv(vals, nil))
}

func TestOpenSecrets_NoNeedsOpensNothingAndNeedsNoKey(t *testing.T) {
	keyPath := keyEnv(t)
	vals, err := openSecrets(&proto.Run{Secrets: map[string]string{"A": "junk"}}, needing())
	require.NoError(t, err)
	require.Empty(t, vals)
	_, statErr := os.Stat(keyPath)
	require.True(t, os.IsNotExist(statErr), "no key is made for a run without needs")
}

func TestOpenSecrets_MissingKeyFailsNamingIt(t *testing.T) {
	keyEnv(t)
	r := &proto.Run{Secrets: map[string]string{"A_KEY": sealFor(t, "v")}}
	_, err := openSecrets(r, needing("A_KEY", "STRIPE_TEST_KEY", "DB_URL"))
	require.Error(t, err)
	require.Contains(t, err.Error(), "missing run secret DB_URL, STRIPE_TEST_KEY")
	require.NotContains(t, err.Error(), "A_KEY", "a key that is there is not named")
}

func TestOpenSecrets_BlobSealedForAnotherRunnerCannotBeOpened(t *testing.T) {
	keyEnv(t)
	other, _, err := sealbox.GenerateKey()
	require.NoError(t, err)
	blob, err := sealbox.Seal(other, []byte("sk_live_secret"))
	require.NoError(t, err)
	r := &proto.Run{Secrets: map[string]string{"STRIPE_TEST_KEY": base64.StdEncoding.EncodeToString(blob)}}
	_, err = openSecrets(r, needing("STRIPE_TEST_KEY"))
	require.ErrorContains(t, err, "STRIPE_TEST_KEY cannot be opened with this runner's key")
	require.NotContains(t, err.Error(), "sk_live_secret")
}

func TestSecretEnv_HooksGetOnlyTheirRecipesNeeds(t *testing.T) {
	vals := map[string]string{"A": "1", "B": "2"}
	require.Equal(t, []string{"A=1"}, secretEnv(vals, &Recipe{Needs: []string{"A"}}))
	require.Empty(t, secretEnv(vals, &Recipe{}))
}

// commitRecipe writes run.yaml to the checkout's default branch.
func commitRecipe(t *testing.T, yaml string) string {
	t.Helper()
	dir := gitRepo(t)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, RecipeDir), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, RecipeDir, "run.yaml"), []byte(yaml), 0o600))
	run(t, dir, "add", ".iamhero")
	run(t, dir, "commit", "-q", "-m", "recipe")
	return dir
}

func TestRecipe_ParsesNeeds(t *testing.T) {
	dir := commitRecipe(t, "needs: [STRIPE_TEST_KEY, DB_URL]\n")
	rc, err := snapshotRecipe(t.Context(), dir, t.TempDir())
	require.NoError(t, err)
	require.Equal(t, []string{"STRIPE_TEST_KEY", "DB_URL"}, rc.Needs)
}

func TestRecipe_RefusesBadNeeds(t *testing.T) {
	for name, needs := range map[string]string{
		"lower case":    "[stripe_key]",
		"leading digit": "[1KEY]",
		"duplicate":     "[A, A]",
		"reserved":      "[PATH]",
		"loader":        "[LD_PRELOAD]",
		"own prefix":    "[IAMHERO_RUN]",
		"too long":      "[" + strings.Repeat("A", 65) + "]",
	} {
		t.Run(name, func(t *testing.T) {
			dir := commitRecipe(t, "needs: "+needs+"\n")
			_, err := snapshotRecipe(t.Context(), dir, t.TempDir())
			require.ErrorContains(t, err, "needs")
		})
	}
}

// secretRecipe: setup copies the secret into marks (outside the run folder),
// so the test can see what the hook got.
func secretRecipe(t *testing.T, marks string) string {
	t.Helper()
	return commitRecipe(t, "needs: [STRIPE_TEST_KEY]\nsetup:\n  run: printf %s \"$STRIPE_TEST_KEY\" > \""+marks+"/seen\"\n")
}

func TestRun_HookGetsTheSecretAndItNeverLandsInTheRunFolder(t *testing.T) {
	keyEnv(t)
	marks := t.TempDir()
	checkout := secretRecipe(t, marks)
	hub := &scriptHub{runs: []*proto.Run{{
		ID: runA, TaskKey: "HERO-1", Mode: model.ModeTest, Repos: []string{"tggo/iamhero.dev"},
		Secrets: map[string]string{"STRIPE_TEST_KEY": sealFor(t, "sk_test_abc")},
	}}, folders: map[string]bool{}}
	l := newLoop(t, hub, "sleep", "0.01")
	l.Cfg.Repos = map[string]string{"tggo/iamhero.dev": checkout}
	l.Cfg.NoGH = true
	runUntil(t, l, func() bool { return last(hub.states()) == model.RunCleaned })

	seen, err := os.ReadFile(filepath.Join(marks, "seen")) //nolint:gosec // test temp file
	require.NoError(t, err)
	require.Equal(t, "sk_test_abc", string(seen))
	require.NoError(t, filepath.WalkDir(l.Cfg.DataDir, func(p string, d os.DirEntry, werr error) error {
		require.NoError(t, werr)
		if !d.IsDir() {
			b, rerr := os.ReadFile(p) //nolint:gosec // test temp tree
			require.NoError(t, rerr)
			require.NotContains(t, string(b), "sk_test_abc", p)
		}
		return nil
	}))
}

func TestRun_MissingSecretFailsBeforeSetupNamingTheKey(t *testing.T) {
	keyEnv(t)
	marks := t.TempDir()
	checkout := secretRecipe(t, marks)
	hub := &scriptHub{runs: []*proto.Run{{ID: runA, TaskKey: "HERO-1", Mode: model.ModeTest, Repos: []string{"tggo/iamhero.dev"}}}, folders: map[string]bool{}}
	l := newLoop(t, hub, "sleep", "0.01")
	l.Cfg.Repos = map[string]string{"tggo/iamhero.dev": checkout}
	l.Cfg.NoGH = true
	runUntil(t, l, func() bool { return last(hub.states()) == model.RunCleaned })

	require.NotContains(t, hub.states(), model.RunRunning)
	require.NoFileExists(t, filepath.Join(marks, "seen"), "setup never ran")
	hub.mu.Lock()
	defer hub.mu.Unlock()
	require.Len(t, hub.errs, 1)
	require.Contains(t, hub.errs[0], "missing run secret STRIPE_TEST_KEY")
}

// The agent gets only the secrets the recipe marks `agent: true` (HERO-263);
// the hooks still get every need.
func TestRecipe_AgentSecretsAreOptIn(t *testing.T) {
	dir := commitRecipe(t, "needs:\n  - STRIPE_TEST_KEY\n  - {name: DB_URL, agent: true}\n  - name: OTHER\n")
	rc, err := snapshotRecipe(t.Context(), dir, t.TempDir())
	require.NoError(t, err)
	require.Equal(t, []string{"STRIPE_TEST_KEY", "DB_URL", "OTHER"}, rc.Needs)
	require.Equal(t, []string{"DB_URL"}, rc.AgentNeeds)

	vals := map[string]string{"STRIPE_TEST_KEY": "s", "DB_URL": "d", "OTHER": "o"}
	require.Equal(t, []string{"DB_URL=d"}, agentSecretEnv(vals, []*Recipe{rc}))
	require.Empty(t, agentSecretEnv(vals, []*Recipe{{Needs: []string{"STRIPE_TEST_KEY"}}}), "no mark, no secret for the agent")
	require.ElementsMatch(t, []string{"STRIPE_TEST_KEY=s", "DB_URL=d"}, secretEnv(vals, &Recipe{Needs: []string{"STRIPE_TEST_KEY", "DB_URL"}}))
}
