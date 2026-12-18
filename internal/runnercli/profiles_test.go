package runnercli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

// The runner finds ~/.claude and $CLAUDE_CONFIG_DIR by itself when they
// exist, lists the named ones too, and lists a folder once: under the name
// the owner gave it.
func TestClaudeProfiles_FoundAndNamed(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(home, ".claude"), 0o700))
	work := filepath.Join(home, ".claude-work")
	require.NoError(t, os.Mkdir(work, 0o700))

	cfg := &Config{}
	got := cfg.ClaudeProfiles(env(nil), home)
	require.Len(t, got, 1)
	assert.Equal(t, "default", got[0].Name)
	assert.True(t, got[0].Found)

	got = cfg.ClaudeProfiles(env(map[string]string{"CLAUDE_CONFIG_DIR": work}), home)
	require.Len(t, got, 2)
	assert.Equal(t, "CLAUDE_CONFIG_DIR", got[1].Name)

	cfg.Profiles = []ProfileEntry{{Name: "work", Dir: work}}
	got = cfg.ClaudeProfiles(env(map[string]string{"CLAUDE_CONFIG_DIR": work}), home)
	require.Len(t, got, 2, "the folder is listed once, under its own name")
	assert.Equal(t, []string{"work", "default"}, []string{got[0].Name, got[1].Name})

	assert.Empty(t, (&Config{}).ClaudeProfiles(env(nil), t.TempDir()), "a fresh machine has no profile")
	assert.Empty(t, (&Config{}).ClaudeProfiles(env(nil), ""), "no home, nothing to look under")
}

// fakeAuth answers `claude auth status` per folder from a table; it counts the
// calls so the cache is visible.
type fakeAuth struct {
	byDir map[string]string
	calls int
}

func (f *fakeAuth) run(_ context.Context, dir string) (string, error) {
	f.calls++
	if out, ok := f.byDir[dir]; ok {
		return out, nil
	}
	return "", errors.New("claude: not found")
}

func readerWith(f *fakeAuth) *ProfileReader {
	return &ProfileReader{auth: f.run, now: time.Now, cache: map[string]cachedAccount{}}
}

const rawEmail = "alice.private@example.com"

func signedIn(email, tier string) string {
	b, _ := json.Marshal(map[string]any{
		"loggedIn": true, "authMethod": "claude.ai", "email": email, "orgId": "org-uuid-1234",
		"orgName": email + "'s Organization", "subscriptionType": "max", "planTier": tier,
		"storedLoginOrganizationUuid": "uuid-5678", "loginExpiresAt": "2027-01-14T05:30:17.093Z",
	})
	return string(b)
}

// S1: two logins on one machine. Hello lists both with masked e-mail, the
// organisation and the plan; nothing in what is sent holds the raw address, an
// account id, an expiry or a path.
func TestProfilesStatus_TwoLoginsAreMaskedAndNothingPrivateIsSent(t *testing.T) {
	home := t.TempDir()
	def := filepath.Join(home, ".claude")
	work := filepath.Join(home, "secret-place", ".claude-work")
	require.NoError(t, os.MkdirAll(def, 0o700))
	require.NoError(t, os.MkdirAll(work, 0o700))
	cfg := &Config{Profiles: []ProfileEntry{{Name: "work", Dir: work}}}
	fa := &fakeAuth{byDir: map[string]string{
		def:  signedIn(rawEmail, "pro"),
		work: signedIn("bob.team@corp.example", "team"),
	}}
	r := readerWith(fa)

	st := r.Status(context.Background(), cfg, env(nil), home)
	require.Len(t, st, 2)
	assert.Equal(t, model.Profile{Name: "work", Exists: true, Login: "in", Email: "b***@corp.example", Org: "b***@corp.example's Organization", Plan: "team"}, st[0])
	assert.Equal(t, model.Profile{Name: "default", Exists: true, Login: "in", Email: "a***@example.com", Org: "a***@example.com's Organization", Plan: "pro", Default: true}, st[1])

	hello := &proto.Hello{Version: "v1", Profiles: st, Doctor: r.Doctor(context.Background(), cfg, env(nil), home)}
	raw, err := json.Marshal(hello)
	require.NoError(t, err)
	for _, secret := range []string{rawEmail, "alice.private", "bob.team", "org-uuid-1234", "uuid-5678", "2027-01-14", "secret-place", home} {
		assert.NotContains(t, string(raw), secret, "hello must not carry %q", secret)
	}

	r.Status(context.Background(), cfg, env(nil), home)
	assert.Equal(t, 2, fa.calls, "the second hello is answered from the cache")
}

func TestProfilesStatus_SignedOutUnknownAndMissing(t *testing.T) {
	home := t.TempDir()
	out := filepath.Join(home, ".claude-out")
	odd := filepath.Join(home, ".claude-odd")
	require.NoError(t, os.Mkdir(out, 0o700))
	require.NoError(t, os.Mkdir(odd, 0o700))
	cfg := &Config{Profiles: []ProfileEntry{{Name: "out", Dir: out}, {Name: "odd", Dir: odd}, {Name: "gone", Dir: filepath.Join(home, "nope")}}}
	fa := &fakeAuth{byDir: map[string]string{out: `{"loggedIn": false}`, odd: "claude auth status: some text, not JSON"}}

	st := readerWith(fa).Status(context.Background(), cfg, env(nil), home)
	assert.Equal(t, []model.Profile{
		{Name: "out", Exists: true, Login: "out"},
		{Name: "odd", Exists: true}, // could not tell: nothing claimed
		{Name: "gone", Exists: false},
	}, st)
	assert.Equal(t, 2, fa.calls, "a folder that is gone is not asked")
}

// Two profiles on one account get a warning that names the profiles, with
// neither address nor path; a folder that is gone is a warning too.
func TestProfileDoctor_SameAccountAndGoneFolder(t *testing.T) {
	home := t.TempDir()
	a := filepath.Join(home, "one")
	b := filepath.Join(home, "two")
	c := filepath.Join(home, "three")
	for _, d := range []string{a, b, c} {
		require.NoError(t, os.Mkdir(d, 0o700))
	}
	cfg := &Config{Profiles: []ProfileEntry{{Name: "one", Dir: a}, {Name: "two", Dir: b}, {Name: "three", Dir: c}, {Name: "gone", Dir: filepath.Join(home, "gone")}}}
	fa := &fakeAuth{byDir: map[string]string{
		a: signedIn(rawEmail, "pro"), b: signedIn("ALICE.PRIVATE@example.com", "pro"), c: signedIn("other@example.com", "pro"),
	}}
	checks := readerWith(fa).Doctor(context.Background(), cfg, env(nil), home)
	require.Len(t, checks, 2)
	assert.Equal(t, "claude profile two", checks[0].Name)
	assert.Contains(t, checks[0].Detail, "same account as the profile one")
	assert.Equal(t, "claude profile gone", checks[1].Name)
	raw, err := json.Marshal(checks)
	require.NoError(t, err)
	for _, secret := range []string{"alice", "ALICE", "example.com", home} {
		assert.NotContains(t, string(raw), secret)
	}
}

func TestProfileAddRemove(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("IAMHERO_RUNNER_CONFIG", filepath.Join(home, "runner.json"))
	require.NoError(t, SaveConfig(&Config{Hub: "https://iamhero.dev", RunnerID: "r1", Name: "mac"}))
	dir := filepath.Join(home, ".claude-work")
	require.NoError(t, os.Mkdir(dir, 0o700))

	var out bytes.Buffer
	require.NoError(t, ProfileAdd(&out, dir, "work"))
	cfg, err := LoadConfig()
	require.NoError(t, err)
	require.Equal(t, []ProfileEntry{{Name: "work", Dir: dir}}, cfg.Profiles)

	require.Error(t, ProfileAdd(&out, dir, "other"), "the same folder twice")
	require.Error(t, ProfileAdd(&out, dir, "WORK"), "the same name twice, any case")
	require.Error(t, ProfileAdd(&out, filepath.Join(home, "nope"), "x"), "a folder that does not exist")
	require.Error(t, ProfileAdd(&out, dir, "bad/name"), "a name with a slash")
	require.Error(t, ProfileAdd(&out, dir, ""))

	out.Reset()
	require.NoError(t, ProfileList(&out))
	assert.Contains(t, out.String(), "work")

	require.Error(t, ProfileRemove(&out, "nope"))
	require.NoError(t, ProfileRemove(&out, "Work"))
	cfg, err = LoadConfig()
	require.NoError(t, err)
	assert.Empty(t, cfg.Profiles)
	_, err = os.Stat(dir)
	require.NoError(t, err, "removing a profile leaves its folder alone")
}

// The default folder is asked about with CLAUDE_CONFIG_DIR removed (set to
// ~/.claude, claude answers "not logged in"); any other folder gets it set.
func TestAuthEnv(t *testing.T) {
	base := []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/elsewhere"}
	assert.Equal(t, []string{"PATH=/bin"}, authEnv(base, "/home/u/.claude", "/home/u"))
	assert.Equal(t, []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/home/u/.claude-work"}, authEnv(base, "/home/u/.claude-work", "/home/u"))
	assert.Equal(t, []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/home/u/.claude"}, authEnv(base, "/home/u/.claude", ""), "no home: the folder is passed as it is")
}
