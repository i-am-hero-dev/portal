package runnercli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/browserwalk"
	qamodel "iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

// qaHub answers the posts of a result one after the other; after the last it says yes.
type qaHub struct {
	autoHub
	answers []error
	posts   []string
	// cancelAt: the heartbeat ends the run once that many posts came; 0 = never.
	cancelAt int
	early    bool // a post came after the run was reported as exited
	ended    bool // a heartbeat of the running run was told to cancel
	left     bool // the run was reported as exited before that
}

// mock is the hub of the walk: the runs of autoHub and a mock that takes results beside them.
func (h *qaHub) mock(t *testing.T) Transport {
	t.Helper()
	poster := mocks.NewQaPoster(t)
	poster.EXPECT().PostQAResult(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(h.post).Maybe()
	return struct {
		*mocks.Transport
		*mocks.QaPoster
	}{hubMock(t, h.beats(t)), poster}
}

func (h *qaHub) beats(t *testing.T) hubScript {
	t.Helper()
	script := h.script(t)
	script.report = func(ctx context.Context, id string, rep *proto.Report) (*proto.ReportReply, error) {
		reply, err := h.report(ctx, id, rep)
		h.mu.Lock()
		defer h.mu.Unlock()
		if rep.State == model.RunExited {
			h.left = h.left || !h.ended
			return reply, err
		}
		reply.Cancel = h.cancelAt > 0 && len(h.posts) >= h.cancelAt
		h.ended = h.ended || reply.Cancel && rep.State == model.RunRunning
		return reply, err
	}
	return script
}

func (h *qaHub) post(_ context.Context, _ string, body json.RawMessage) error {
	exited := h.reported(model.RunExited)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.posts = append(h.posts, string(body))
	h.early = h.early || exited
	if n := len(h.posts); n <= len(h.answers) {
		return h.answers[n-1]
	}
	return nil
}

func (h *qaHub) result(t *testing.T, i int) (res qamodel.Result) {
	t.Helper()
	require.Greater(t, len(h.posts), i)
	require.NoError(t, json.Unmarshal([]byte(h.posts[i]), &res))
	return res
}

// qaStage is a repo with an app, and tools that only pretend to build and start it.
type qaStage struct {
	t        *testing.T
	hub      *qaHub
	loop     *Loop
	run      *proto.Run
	origin   string
	checkout string

	mu     sync.Mutex
	calls  []string // of Docker
	built  []string // the commit of each build command
	agents []*AgentRun
	// said is what the browser reports; nil = each role is itself at the commit built.
	said func(built string) []browserwalk.SignedIn
	// on is called with each docker call before it is answered.
	on    func(call string)
	steps string // what the browser counted; "" = a step of each role
	// write is what the walker writes each time; "" = no file.
	write string
}

const shopRecipe = `verify:
  image: shop/build:1
  generate: ["make gen"]
  commands: ["make test"]
  browser:
    compose: shop.yaml
    service: web
    port: 8080
    ready: /up
    build: ["make app"]
`

const goodResult = `{"commit":"made up","notRun":"I did not feel like it","walked":[{"role":"owner","steps":["opened the shop"]},{"role":"member","steps":["opened the shop"]}],
"findings":[{"key":"mine","kind":"defect","role":"owner","step":"s","item":"S1","issue":"empty-title","what":"w","evidence":"e","caught":"no"}]}`

func newQAStage(t *testing.T, answers ...error) *qaStage {
	t.Helper()
	s := &qaStage{t: t, hub: &qaHub{answers: answers}, origin: gitRepo(t), write: goodResult}
	commitFile(t, s.origin, "shop.yaml", "services:\n  web:\n    image: shop/web:1\n  db:\n    image: mongo:7\n", "compose")
	sha := commitFile(t, s.origin, ".iamhero/run.yaml", shopRecipe, "the epic")
	commitFile(t, s.origin, ".iamhero/run.yaml", "verify:\n  image: other:1\n", "main went on")
	s.checkout = filepath.Join(t.TempDir(), "checkout")
	run(t, s.origin, "clone", "-q", s.origin, s.checkout)
	s.run = &proto.Run{
		ID: runA, TaskKey: "DEMO-1", TaskData: "THE CONTRACT", Mode: model.ModeAuto, Pipeline: model.QAPipeline, MCPToken: "imh_secret",
		AgentHosts: []string{"hub.example.com:443"}, Repos: []string{"alice/portal"},
		EndpointBase: "https://gateway.example.com", EndpointKey: "ck-12345678",
		QA: &model.QAJob{Repo: "alice/portal", SHA: sha, Model: "claude-sonnet-5-6", Roles: []model.QARole{{Name: "owner", Login: "/demo"}, {Name: "member", Login: "/demo?as=member"}}},
	}
	s.loop = newLoop(t, s.hub.mock(t))
	s.loop.HubURL, s.loop.qaAgain = "https://hub.example.com", time.Millisecond
	s.loop.Cfg.Repos = map[string]string{"alice/portal": s.checkout}
	s.loop.StartAgent = s.agent
	s.loop.qaTools = func(v *verifier) {
		assert.Contains(t, v.CacheDir, filepath.Join(reviewsDir, runA), "no code of another branch wrote to this build cache")
		v.docker = s.docker
		v.exec = func(_ context.Context, p *VerifyPlan, cmd string) (string, int, error) {
			if s.on != nil {
				s.on(cmd)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			s.built = append(s.built, cmd+" at "+runGit(p.Folder))
			return "", 0, nil
		}
	}
	return s
}

func runGit(dir string) string {
	out, err := Git(context.Background(), dir, "rev-parse", "HEAD")
	if err != nil {
		return err.Error()
	}
	return out
}

func (s *qaStage) agent(ctx context.Context, a *AgentRun) (<-chan error, func(), error) {
	s.mu.Lock()
	s.agents = append(s.agents, a)
	s.mu.Unlock()
	if s.write != "" {
		assert.NoError(s.t, os.WriteFile(filepath.Join(a.Workspace, resultFile), []byte(s.write), 0o600))
	}
	done := make(chan error, 1)
	done <- nil
	return done, func() {}, ctx.Err()
}

func identity(commit, user, role string) string {
	return fmt.Sprintf(`{"commit":%q,"user":%q,"role":%q}`, commit, user, role)
}

func (s *qaStage) docker(ctx context.Context, args ...string) (string, int, error) {
	call := strings.Join(args, " ")
	s.mu.Lock()
	s.calls = append(s.calls, call)
	s.mu.Unlock()
	if s.on != nil {
		s.on(call)
	}
	switch {
	case args[0] == "wait":
		<-ctx.Done()
		return "", 0, ctx.Err()
	case args[0] == "ps":
		return "c0ffee\n", 0, nil
	case args[0] == "run" && slices.Contains(args, WalkImage):
		i := slices.IndexFunc(args, func(a string) bool { return strings.HasSuffix(a, ":/out") })
		at := runGit(filepath.Join(filepath.Dir(strings.TrimSuffix(args[i], ":/out")), "app", "portal"))
		said := []browserwalk.SignedIn{{Role: "owner", Identity: identity(at, "u1", "owner")}, {Role: "member", Identity: identity(at, "u2", "member")}}
		if s.said != nil {
			said = s.said(at)
		}
		raw, err := json.Marshal(said)
		if err != nil {
			return "", 0, err
		}
		out := strings.TrimSuffix(args[i], ":/out")
		if err = os.WriteFile(filepath.Join(out, browserwalk.StepsFile), []byte(cmp.Or(s.steps, `{"owner":1,"member":1}`)), 0o600); err != nil {
			return "", 0, err
		}
		return "", 0, os.WriteFile(filepath.Join(out, browserwalk.IdentitiesFile), raw, 0o600)
	}
	return "", 0, ctx.Err()
}

func (s *qaStage) work() *qaStage { s.loop.work(context.Background(), s.run); return s }

// last is the reason that the run ended with.
func (s *qaStage) reason() string {
	i := slices.IndexFunc(s.hub.reports, func(r proto.Report) bool { return r.State == model.RunExited })
	require.GreaterOrEqual(s.t, i, 0)
	return s.hub.reports[i].Error
}

// assertClean: everything that was started is gone, by its own name.
func (s *qaStage) assertClean() {
	s.t.Helper()
	all := strings.Join(s.calls, "\n")
	name := checkPrefix + runA + "-qa"
	if strings.Contains(all, "--name "+name+"-browser") {
		assert.Contains(s.t, all, "rm -f -v "+name+"-browser")
	}
	if strings.Contains(all, " up -d --build") {
		assert.Contains(s.t, all, " down -v --remove-orphans")
	}
	if strings.Contains(all, "network connect") {
		assert.Contains(s.t, all, "network rm "+name+"-walk")
	}
	for _, c := range s.calls {
		if strings.HasPrefix(c, "rm ") || strings.HasPrefix(c, "network rm") {
			assert.Contains(s.t, c, runA, "only what is this run's")
		}
	}
	assert.NoDirExists(s.t, filepath.Join(s.loop.Cfg.DataDir, reviewsDir, runA))
}

var errAway = errors.New("connection reset")
