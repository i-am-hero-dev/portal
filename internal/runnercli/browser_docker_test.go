package runnercli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

// TestBrowserCheck_RealDocker runs the whole check on Docker: the "app" is
// mockapot inside the browser image itself, started by a start: command
// that also tries to reach the internet and the host. Needs Docker and
// iamhero/verify-browser:1 built into it; skipped otherwise.
func TestBrowserCheck_RealDocker(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	if testing.Short() {
		t.Skip("starts containers")
	}
	if err := exec.Command("docker", "image", "inspect", BrowserImage).Run(); err != nil {
		t.Skip(BrowserImage + " is not built into Docker")
	}
	folder := t.TempDir()
	b := &BrowserSpec{
		Start: `(wget -q -T 3 -O /dev/null https://example.com && touch /work/leak-internet);` +
			` (wget -q -T 3 -O /dev/null http://host.docker.internal:3000 && touch /work/leak-host);` +
			` mkdir -p /tmp/m && exec mockapot -dir /tmp/m -addr 0.0.0.0:8080`,
		Port: 8080, Pages: []string{"/__ui/"}, Ready: "/__health",
	}
	require.NoError(t, b.fill())
	runID := uniqueRunID(t)
	v := &verifier{CacheDir: t.TempDir(), RunID: runID}
	found, err := v.browserCheck(context.Background(), &VerifyPlan{Folder: folder, Image: BrowserImage, Browser: b})
	require.NoError(t, err)
	t.Log(strings.Join(found, "\n"))
	assert.NotEmpty(t, found, "axe finds real problems in mockapot's dashboard")
	assert.Contains(t, strings.Join(found, "\n"), "axe:")
	assert.Len(t, v.Shots, 4, "one page x 2 widths x 2 themes")
	for _, leak := range []string{"leak-internet", "leak-host"} {
		_, serr := os.Stat(filepath.Join(folder, leak))
		assert.True(t, os.IsNotExist(serr), "the app reached out: %s", leak)
	}
	out := dockerLeftovers("ps", "-a", runID)
	assert.Empty(t, strings.TrimSpace(out), "containers are removed")
	nets := dockerLeftovers("network", "ls", runID)
	assert.Empty(t, strings.TrimSpace(nets), "the check network is removed")
}

// TestBrowserCheck_RunIDsDoNotCollide: two runs of these tests, at the same
// time or after a killed one, must not share container or network names.
func TestBrowserCheck_RunIDsDoNotCollide(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		id := uniqueRunID(t)
		assert.False(t, seen[id], id)
		seen[id] = true
	}
}

// TestBrowserCheck_RealCompose: compose mode on Docker. The compose file is
// read from the checkout's default branch, not from the run folder, whose
// copy publishes a port and is ignored; the service still cannot reach out.
func TestBrowserCheck_RealCompose(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	if testing.Short() {
		t.Skip("starts containers")
	}
	if err := exec.Command("docker", "image", "inspect", BrowserImage).Run(); err != nil {
		t.Skip(BrowserImage + " is not built into Docker")
	}
	checkout := gitRepo(t)
	compose := "services:\n  web:\n    image: " + BrowserImage + "\n    entrypoint: [\"sh\", \"-c\"]\n" +
		"    command: [\"(wget -q -T 3 -O /dev/null https://example.com && echo LEAK); mkdir -p /tmp/m && exec mockapot -dir /tmp/m -addr 0.0.0.0:8080\"]\n"
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "ui.yaml"), []byte(compose), 0o600))
	run(t, checkout, "add", "ui.yaml")
	run(t, checkout, "commit", "-q", "-m", "ui")
	run(t, checkout, "update-ref", "refs/remotes/origin/main", "HEAD")
	folder := t.TempDir()
	// The run folder's copy would publish a port: never used.
	require.NoError(t, os.WriteFile(filepath.Join(folder, "ui.yaml"), []byte(compose+"    ports: [\"18080:8080\"]\n"), 0o600))

	b := &BrowserSpec{Compose: "ui.yaml", Service: "web", Port: 8080, Ready: "/__health", Pages: []string{"/__ui/"}}
	require.NoError(t, b.fill())
	runID := uniqueRunID(t)
	v := &verifier{CacheDir: t.TempDir(), RunID: runID}
	found, err := v.browserCheck(context.Background(), &VerifyPlan{Folder: folder, Checkout: checkout, Browser: b})
	require.NoError(t, err)
	t.Log(strings.Join(found, "\n"))
	assert.Contains(t, strings.Join(found, "\n"), "axe:")
	assert.Len(t, v.Shots, 4)
	out := dockerLeftovers("ps", "-a", runID)
	assert.Empty(t, strings.TrimSpace(out), "the project is down")
}

// HERO-307: the app's external calls go through mockapot in proxy mode;
// a stubbed call is answered, an unknown one is a finding.
func TestBrowserCheck_RealMocks(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	if testing.Short() {
		t.Skip("starts containers")
	}
	if err := exec.Command("docker", "image", "inspect", BrowserImage).Run(); err != nil {
		t.Skip(BrowserImage + " is not built into Docker")
	}
	checkout := gitRepo(t)
	stub := `{"request":{"method":"GET","url":"/v1/ping"},"response":{"status":200,"body":"pong"}}`
	require.NoError(t, os.MkdirAll(filepath.Join(checkout, "testdata", "mocks", "mappings"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "testdata", "mocks", "mappings", "ping.json"), []byte(stub), 0o600))
	run(t, checkout, "add", "testdata")
	run(t, checkout, "commit", "-q", "-m", "mocks")
	run(t, checkout, "update-ref", "refs/remotes/origin/main", "HEAD")

	// The app: a page server (mockapot again) plus a loop that calls the
	// external API through the proxy it was given; it writes what it got.
	start := `mkdir -p /tmp/a && (mockapot -dir /tmp/a -addr 0.0.0.0:8080 &) && ` +
		`while true; do wget -q -O /tmp/ping https://api.example.com/v1/ping; wget -q -O /dev/null https://api.example.com/v1/other; sleep 1; done`
	b := &BrowserSpec{Start: start, Port: 8080, Ready: "/__health", Pages: []string{"/__health"}, Mocks: "testdata/mocks"}
	require.NoError(t, b.fill())
	runID := uniqueRunID(t)
	v := &verifier{CacheDir: t.TempDir(), RunID: runID}
	found, err := v.browserCheck(context.Background(), &VerifyPlan{Folder: checkout, Checkout: checkout, Image: BrowserImage, Browser: b})
	require.NoError(t, err)
	all := strings.Join(found, "\n")
	t.Log(all)
	assert.Contains(t, all, "(mocks) no stub for GET https://api.example.com/v1/other")
	assert.NotContains(t, all, "/v1/ping", "the stubbed call was answered")
	out := dockerLeftovers("ps", "-a", runID)
	assert.Empty(t, strings.TrimSpace(out), "app and mockapot are removed")
}

// uniqueRunID is a run id no other run of these tests shares. The container
// and network names come from the run id, so a fixed id made two overlapping
// runs, or a leftover from a killed one, take each other's names and fail
// ("network name already in use"). The "docker ps" check at the end filters on
// the same id, so it sees only this run's containers.
func uniqueRunID(t *testing.T) string {
	t.Helper()
	b := make([]byte, 5)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return "itest-" + hex.EncodeToString(b)
}

// dockerLeftovers lists the ids of what docker still holds under this run's
// names: `docker <cmd...> --filter name=iamhero-check-<runID> -q`. The run id is
// the test's own random hex, so it is not outside input.
func dockerLeftovers(cmd ...string) string {
	runID := cmd[len(cmd)-1]
	args := make([]string, 0, len(cmd)+2)
	args = append(args, cmd[:len(cmd)-1]...)
	args = append(args, "--filter", "name=iamhero-check-"+runID, "-q")
	out, _ := exec.Command("docker", args...).Output() //nolint:gosec // G204: fixed docker subcommands and the test's own run id
	return string(out)
}
