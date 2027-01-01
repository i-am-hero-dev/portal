//go:build night

package runnercli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/testfiles"
)

// testingAgent runs the tests of its folder on the first message.
var testingAgent = strings.NewReplacer(
	"say()", "AGENT_LOG=$CLAUDE_CONFIG_DIR/agent.log\nsay()",
	`"text":"working"}]}}' ;;`, `"text":"working"}]}}'
          out=$(go test -count=1 ./... 2>&1 | tail -20 | tr '\n\t"\\' '    ')
          say "{\"type\":\"assistant\",\"message\":{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"tests: $out cache: $(ls /gocache/build | wc -l | tr -d ' ')\"}]}}" ;;`,
).Replace(listeningAgent)

// pingsMongo is a test of the repo that needs the recipe's MongoDB. It speaks
// the wire protocol itself: the box downloads no modules.
const pingsMongo = `package demo

import (
	"bytes"
	"net"
	"os"
	"testing"
	"time"
)

func TestPing(t *testing.T) {
	doc := "\x10ping\x00\x01\x00\x00\x00\x02$db\x00\x06\x00\x00\x00admin\x00\x00"
	doc = string([]byte{byte(len(doc) + 4), 0, 0, 0}) + doc
	msg := "\x01\x00\x00\x00\x00\x00\x00\x00\xdd\x07\x00\x00\x00\x00\x00\x00\x00" + doc
	msg = string([]byte{byte(len(msg) + 4), 0, 0, 0}) + msg
	var last error
	for range 60 {
		c, err := net.Dial("tcp", os.Getenv("SANDBOX_FWD_MONGO"))
		if err == nil {
			_ = c.SetDeadline(time.Now().Add(2 * time.Second))
			_, _ = c.Write([]byte(msg))
			got := make([]byte, 512)
			var n int
			n, err = c.Read(got)
			_ = c.Close()
			if bytes.Contains(got[:n], []byte("ok\x00")) {
				return
			}
		}
		last = err
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatal("no answer from MongoDB: ", last)
}
`

var mongoRecipe = `
needs:
  - name: TEST_CREDENTIAL
    agent: true
settings:
  model: opus
setup:
  run: >-
    docker run -d --name $IAMHERO_RUN-mongo --label iamhero.test=1 --label iamhero.test.pid=` + strconv.Itoa(os.Getpid()) + `
    --rm --init --memory 512m --memory-swap 512m --entrypoint timeout -p $IAMHERO_VM_HOST::27017 mongo:7
    -k 10 1800 docker-entrypoint.sh mongod --wiredTigerCacheSizeGB 0.25 &&
    echo "mongo=$(docker port $IAMHERO_RUN-mongo 27017)" >> $IAMHERO_FORWARDS
teardown:
  run: docker rm -fv $IAMHERO_RUN-mongo
`

// A hosted session in the real box runs the repo's tests against the MongoDB
// of the repo's recipe; it is gone after the session.
func TestHostedKit_TestsReachTheRecipesMongo(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("a box reaches the services of its host through Docker Desktop only")
	}
	t.Parallel()
	remote := t.TempDir()
	checkout, github := gitRepo(t), filepath.Join(remote, "alice", "portal.git")
	require.NoError(t, os.MkdirAll(filepath.Join(checkout, RecipeDir), 0o700))
	for name, text := range map[string]string{
		"go.mod": "module demo\n\ngo 1.27\n", "ping_test.go": pingsMongo, filepath.Join(RecipeDir, "run.yaml"): mongoRecipe,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(checkout, name), []byte(text), 0o600))
	}
	run(t, checkout, "add", ".")
	commitNamed(t, checkout, "tests.txt")
	require.NoError(t, os.MkdirAll(filepath.Dir(github), 0o700))
	run(t, remote, "clone", "-q", "--bare", checkout, github)

	image := agentImageFor(t, testingAgent)
	e := startSendEnv(t, testingAgent, true, func(e *sendEnv) {
		e.repo, e.github, e.image = "alice/portal", "file://"+remote+"/", image
		require.NoError(t, e.runs.Set(t.Context(), e.rn.TenantID, e.run.ID, bson.D{{Key: "repos", Value: []string{"alice/portal"}}, {Key: "pipeline", Value: model.SessionPipeline}}))
	})
	mongo := agentName(e.run.ID.Hex()) + "-mongo"
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-fv", mongo).Run() }) //nolint:noctx,gosec // a failed test leaves it
	require.Equal(t, mongo, containers(t, mongo))
	require.Contains(t, e.log(), "START planted-key-4711 ", "the recipe's secret")
	require.Contains(t, e.log(), "--settings "+settingsDir(e.cfg.DataDir, e.run.ID.Hex()))
	if !assertStored(e, "tests: ok", 3*time.Minute) {
		t.Fatal("the tests did not pass in the box")
	}
	require.False(t, e.stored("cache: 0"), "go built into the session's cache")

	e.finishes()
	require.Empty(t, containers(t, mongo))
	require.NoDirExists(t, runGoCacheDir(e.cfg.DataDir, e.run.ID.Hex()))
	require.NoDirExists(t, recipesDir(e.cfg.DataDir, e.run.ID.Hex()))
}

func assertStored(e *sendEnv, text string, within time.Duration) bool {
	for end := time.Now().Add(within); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if e.stored(text) {
			return true
		}
		if e.stored("tests: ") {
			break
		}
	}
	return e.stored(text)
}

func containers(t *testing.T, name string) string {
	t.Helper()
	out, err := exec.Command("docker", "ps", "-a", "--filter", "name=^"+name, "--format", "{{.Names}}").Output() //nolint:noctx,gosec // a name of this test
	require.NoError(t, err)
	return strings.TrimSpace(string(out))
}

// removeBox removes the containers and networks of a session. A test that ends
// early leaves them: the box outlives its keeper.
func removeBox(t *testing.T, session string) {
	t.Helper()
	docker := func(args ...string) []string {
		out, err := exec.Command("docker", args...).CombinedOutput() //nolint:noctx,gosec // runs in a cleanup, on names of this test
		if err != nil {
			t.Errorf("docker %s: %v: %s", strings.Join(args, " "), err, out)
			return nil
		}
		return strings.Fields(string(out))
	}
	named := "name=^kept-" + session + "-"
	if ids := docker("ps", "-aq", "--filter", named); len(ids) > 0 {
		docker(append([]string{"rm", "-fv"}, ids...)...)
	}
	if ids := docker("network", "ls", "-q", "--filter", named); len(ids) > 0 {
		docker(append([]string{"network", "rm"}, ids...)...)
	}
}

// agentImageFor builds an image with Go and this script as claude. Its tag and
// the pid in it tell scripts/docker-sweep.sh what a killed test left.
func agentImageFor(t *testing.T, script string) string {
	t.Helper()
	dir, tag := t.TempDir(), "iamhero-test/agent:"+strconv.Itoa(os.Getpid())+"-"+bson.NewObjectID().Hex()
	testfiles.WriteProgram(t, filepath.Join(dir, "claude"), []byte(script))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM golang:1.27-alpine\nCOPY --chmod=755 claude /usr/local/bin/claude\nENV GOTOOLCHAIN=local GOPROXY=off GOFLAGS=-buildvcs=false\n"), 0o600))
	out, err := exec.Command("docker", "build", "-q", "-t", tag, dir).CombinedOutput() //nolint:noctx,gosec // made above
	require.NoError(t, err, string(out))
	t.Cleanup(func() { _ = exec.Command("docker", "rmi", tag).Run() }) //nolint:noctx,gosec // made above
	return tag
}
