//go:build night

package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/keeper"
	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/testfiles"
)

// listeningAgent works until it is told to finish. It writes down every start
// and every message it takes, and echoes messages as Claude Code does.
const listeningAgent = `#!/bin/sh
say() { printf '%s\n' "$1"; }
echo "START $TEST_CREDENTIAL $*" >> "$AGENT_LOG"
while IFS= read -r line; do
  case "$line" in
    *'"subtype":"initialize"'*)
      rid=$(printf '%s' "$line" | sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p')
      say "{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"$rid\"}}" ;;
    *'"type":"user"'*)
      printf 'MESSAGE %s\n' "$line" >> "$AGENT_LOG"
      printf '%s\n' "$line" | sed 's/"type":"user"/"type":"user","isReplay":true/'
      case "$line" in
        *'please finish'*) say '{"type":"result","subtype":"success","result":"finished"}' ;;
        *) say '{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"working"}]}}' ;;
      esac ;;
  esac
done
`

// silentAgent takes its very first message without a word. It is marked as
// silent before it writes the message down: a test may kill it right after.
var silentAgent = strings.NewReplacer(
	`      printf 'MESSAGE`, `      silent=; [ -e "$AGENT_LOG.started" ] || { silent=yes; touch "$AGENT_LOG.started"; }
      printf 'MESSAGE`,
	`      printf '%s\n' "$line" | sed 's/"type":"user"/`, `      [ -z "$silent" ] || continue
      printf '%s\n' "$line" | sed 's/"type":"user"/`,
).Replace(listeningAgent)

// sendEnv is a running session of a real keeper process and the real hub
// services in between.
type sendEnv struct {
	hubNews
	fastReopen   bool // the fixture rejects events or a reopen
	restoreWait  time.Duration
	unresponsive atomic.Bool   // keeper deliberately made unresponsive before opening this pool
	stopAgain    time.Duration // see keeperPool
	t            *testing.T
	db           *mg.Session
	cmds         service.SessionCommands
	runs         *storage.RunStorage
	approvals    *service.SessionApprovals // nil = the hub knows of no request
	syncs        atomic.Int64              // how often a runner told of its open requests
	staled       atomic.Int64              // requests the hub refused as of a stale lease
	rn           *model.Runner
	run          *model.Run
	cfg          *Config
	dir, hub     string
	binary       string
	pool         *keeperPool
	stop         func()
	mu           sync.Mutex
	// others, unless nil, are the runs beside the pool of a runner with one place.
	others *atomic.Int32
	lose   func(*proto.CommandRequest) bool // drops the answer to an exchange the hub carried out
	// refuseIdle, until it is closed, keeps the hub from hearing that a turn is over.
	refuseIdle chan struct{}
	// ingest runs when events arrive, before the hub stores them; true refuses them.
	ingest         func(*proto.SessionBatch) bool
	relaunching    func()
	onReopenLocked func()
	retryTick      chan time.Time
	// reported runs once the hub stored a report, before it answers; true
	// drops the answer. Set it in before.
	reported func(sent *proto.Report, state string) bool
	tune     func(*client.SessionConfig) // changes how the agent is started
	// start makes it a session in a given folder (set it in before).
	start *proto.Start
	// repo makes it a session in a copy of this repo (set it in before).
	repo   string
	github string // where repo is fetched from and pushed to
	// job makes it a run of an orchestrator (set it in before, and store it).
	job *model.OrchestratorJob
	// status hears of the hand-over to review; nil = the hub refuses it.
	status service.TaskStatus
	// image runs the agent in the real Docker box (set it in before).
	image  string
	beat   time.Duration            // how soon a Stop is heard; 0 = as a runner does
	awake  func(*zap.Logger) func() // nil = as a runner does
	giveUp time.Duration            // 0 = as a runner does
}

func newSendEnv(t *testing.T) *sendEnv { return startSendEnv(t, listeningAgent, true) }

// answers: wait until the agent has shown that it took the first message.
// before runs once the run is stored, before the session starts.
func startSendEnv(t *testing.T, script string, answers bool, before ...func(*sendEnv)) *sendEnv {
	t.Helper()
	cmds, rn, r, db := commandFixtureDB(t)
	e := &sendEnv{t: t, db: db, rn: rn, runs: cmds.Runs.(*storage.RunStorage)}
	cmds.Tasks, cmds.Runners = anyTask{}, onlineMachine{}
	e.cmds = cmds
	session := newUUID()
	require.NoError(t, e.runs.Set(t.Context(), rn.TenantID, r.ID, bson.D{{Key: "sessionID", Value: session}, {Key: "mode", Value: model.ModeAuto}, {Key: "taskKey", Value: "DEMO-1"}, {Key: "taskID", Value: bson.NewObjectID()}}))
	e.run = r
	for _, f := range before {
		f(e)
	}
	runs, err := service.NewRuns(service.RunConfig{Runs: e.runs, Tasks: anyTask{}, Available: alwaysAvailable{}, Workflows: quietWorkflows{}, Log: zap.NewNop()})
	require.NoError(t, err)
	runs.SetTokens(freshTokens{})
	if e.status != nil {
		runs.SetAgentRuns(nil, e.status)
		runs.SetDelivery(appOpens{}, nil)
	}
	e.serve(runs)

	e.dir = processDir(t)
	e.binary = filepath.Join(e.dir, "iamhero")
	placeKeeper(t, e.binary)
	testfiles.WriteProgram(t, filepath.Join(e.dir, "claude"), []byte(script))
	e.cfg = &Config{DataDir: filepath.Join(e.dir, "data"), KeeperSessions: true, NoGH: true, github: e.github, claudeDir: filepath.Join(e.dir, "owner-claude"), agentImage: e.image}
	e.pool = e.open()
	if e.image != "" {
		t.Cleanup(func() { removeBox(t, session) }) // after the keeper is gone, before the folders go
	}
	t.Cleanup(func() { e.kill(); e.stop() })
	work, says := filepath.Join(e.cfg.DataDir, "runs", r.ID.Hex()), "hello"
	first := &proto.Run{ID: r.ID.Hex(), LeaseEpoch: r.LeaseEpoch, TaskKey: "DEMO-1", Title: "hello", MCPToken: "planted-first-token-4711", Goal: e.goal(), Start: e.start}
	if e.job != nil {
		first.Orchestrator, first.Rules, first.Stay = true, e.job.Rules, e.job.Tick != nil
	}
	switch {
	case e.repo != "":
		first.Repos = []string{e.repo}
		loop := &Loop{Hub: NewClient(e.hub, "paired"), Cfg: e.cfg, Log: zap.NewNop(), Beat: time.Minute, keepers: e.pool}
		work, err = loop.hostedFolder(proto.WithLeaseEpoch(t.Context(), r.LeaseEpoch), first)
		require.NoError(t, err)
	case e.start != nil:
		work, says = e.start.Folder, e.start.Prompt
	default:
		require.NoError(t, os.MkdirAll(work, 0o700))
	}
	starter := &Loop{Hub: NewClient(e.hub, "paired"), Cfg: e.cfg, Log: zap.NewNop(), Beat: time.Minute, keepers: e.pool}
	id := session
	require.NoError(t, starter.startClaude(proto.WithLeaseEpoch(t.Context(), r.LeaseEpoch), first, func() (host.Spec, client.SessionConfig, error) {
		defer func() { id = newUUID() }()
		if e.start == nil { // a failed start removes it
			require.NoError(t, os.MkdirAll(work, 0o700))
		}
		return e.prepare(first, id, work)
	}))
	if answers {
		require.True(t, e.waitForHub(func() bool { return e.stored("working") }, 20*time.Second), "missing first agent reply")
		require.Equal(t, 1, e.messages(says), "the agent answered; its log (empty: it could not write one): %q", e.log())
	} else {
		// A silent agent writes only its local log, without a hub event.
		eventually(t, func() bool { return e.messages(says) == 1 }, 20*time.Second, 20*time.Millisecond)
	}
	return e
}

// open starts a runner process over the same folder.
func (e *sendEnv) open() *keeperPool {
	pool := &keeperPool{poll: testPoll, beat: e.beat, stopAgain: e.stopAgain, awake: e.awake, giveUp: e.giveUp, launch: func(_ context.Context, r *proto.Run, id, work string) (client.SessionConfig, error) {
		_, sc, err := e.prepare(r, id, work)
		return sc, err
	}}
	pool.onReopenLocked = e.onReopenLocked
	if e.others != nil {
		pool.places.limit, pool.places.others = 1, func() (int, int) { return int(e.others.Load()), 0 }
	}
	e.configureWaits(pool)
	_, e.stop = openKeeperPool(e.t.Context(), NewClient(e.hub, "paired"), e.cfg, zaptest.NewLogger(e.t, zaptest.Level(zap.WarnLevel)), pool)
	pool.binary = e.binary
	return pool
}

// kill ends the agent and its keeper as a crash or a reboot does.
func (e *sendEnv) kill() { e.killRun(e.run.ID.Hex()) }

func (e *sendEnv) killRun(run string) {
	dirs, err := filepath.Glob(filepath.Join(keeperBase(e.cfg.DataDir, run), "[0-9]*"))
	require.NoError(e.t, err)
	for _, d := range dirs {
		info, err := keeper.ReadInfo(d)
		if err != nil {
			continue
		}
		for _, pid := range []int{info.KeeperPID, info.AgentPID} {
			if pid > 1 {
				if err = syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
					e.t.Log(err)
				}
			}
		}
	}
}

func (e *sendEnv) log() string {
	dir := e.dir
	if e.image != "" { // the box has only the folders of the run
		dir = filepath.Join(e.cfg.DataDir, "claude", e.run.ID.Hex())
	}
	raw, err := os.ReadFile(filepath.Join(dir, "agent.log"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		e.t.Error("the agent's log: ", err)
	}
	return string(raw)
}

// stored reports whether the hub's events contain this text.
func (e *sendEnv) stored(text string) bool {
	page, err := e.cmds.Store.(*storage.SessionStore).SessionPage(e.person(), e.fresh(), service.SessionWindow, nil)
	require.NoError(e.t, err)
	raw, err := json.Marshal(page)
	require.NoError(e.t, err)
	return strings.Contains(string(raw), text)
}

// messages counts how often the agent was given a message with this text.
func (e *sendEnv) messages(text string) int {
	n := 0
	for _, line := range strings.Split(e.log(), "\n") {
		if strings.HasPrefix(line, "MESSAGE ") && strings.Contains(line, text) {
			n++
		}
	}
	return n
}

// openToTheBox lets the agent of a box write its log in a rootless Docker, as
// the CI machines have it: there the runner's uid means another user inside.
func openToTheBox(dir string) error {
	if out, err := exec.Command("docker", "info", "-f", "{{.SecurityOptions}}").Output(); err != nil || !strings.Contains(string(out), "rootless") { //nolint:noctx // a local lookup
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o777) //nolint:gosec // see above
}

// prepare builds the agent's start, as the loop does for a sandbox.
func (e *sendEnv) prepare(r *proto.Run, id, work string) (spec host.Spec, sc client.SessionConfig, err error) {
	if e.image != "" {
		loop := &Loop{Hub: NewClient(e.hub, "paired"), HubURL: "https://hub.example.com", Cfg: e.cfg, Log: zaptest.NewLogger(e.t), Beat: time.Minute, keepers: e.pool}
		r.Mode, r.EndpointBase, r.EndpointKey = model.ModeAuto, "https://model.example.com", "invented-key"
		r.Secrets = map[string]string{"TEST_CREDENTIAL": sealFor(e.t, "planted-key-4711")}
		if err = openToTheBox(loop.configDir(r.ID)); err != nil {
			return spec, sc, err
		}
		return loop.hostedConfig(proto.WithLeaseEpoch(e.t.Context(), r.LeaseEpoch), r, id, work)
	}
	spec, sc, err = e.cfg.PrepareKeeper(e.binary, r, id, work, transport.Local{Binary: filepath.Join(e.dir, "claude")})
	if err != nil {
		return spec, sc, err
	}
	endsAlone(&sc)
	sc.Env = []string{"AGENT_LOG=" + filepath.Join(e.dir, "agent.log"), "TEST_CREDENTIAL=" + r.MCPToken}
	if e.tune != nil {
		e.tune(&sc)
	}
	return spec, sc, nil
}

// A start that cannot be prepared is an error for the test, not a panic.
func TestPrepare_ReturnsTheErrorOfAnInvalidWorkspace(t *testing.T) {
	t.Parallel()
	e := &sendEnv{t: t, cfg: &Config{DataDir: t.TempDir()}, dir: t.TempDir(), tune: func(*client.SessionConfig) { t.Error("there is nothing to tune") }}
	_, _, err := e.prepare(&proto.Run{ID: "0123456789abcdef01234567", TaskKey: "DEMO-1"}, "session", "relative/folder")
	require.ErrorContains(t, err, "absolute workspace")
}
