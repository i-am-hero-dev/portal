package runnercli

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/browserwalk"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func hubSays(status int, why string) error {
	return &HubError{Path: "/x", Status: status, Message: `{"error":{"message":"` + why + `"}}`}
}

func TestQAResult_Corrections(t *testing.T) {
	refused := hubSays(http.StatusUnprocessableEntity, "nothing was walked as the role member")
	t.Run("the third is taken", func(t *testing.T) {
		s := newQAStage(t, refused, refused).work()
		require.Len(t, s.agents, 3)
		assert.Empty(t, s.agents[0].GoOn)
		for _, a := range s.agents[1:] {
			assert.Contains(t, a.GoOn, "nothing was walked as the role member")
			assert.Equal(t, s.agents[0].SessionID, a.SessionID, "the same walker goes on")
		}
		assert.Len(t, s.hub.posts, 3)
		assert.Empty(t, s.reason())
	})
	t.Run("the third is refused too", func(t *testing.T) {
		s := newQAStage(t, refused, refused, refused).work()
		assert.Len(t, s.agents, 3, "two corrections and no more")
		require.Len(t, s.hub.posts, 4)
		last := s.hub.result(t, 3)
		assert.Contains(t, last.NotRun, "refused 3 times")
		assert.Empty(t, last.Findings)
		assert.Empty(t, last.Walked)
		s.assertClean()
	})
	t.Run("no file, and a file that is no JSON", func(t *testing.T) {
		for _, text := range []string{"", "{oops"} {
			s := newQAStage(t)
			s.write = text
			s.work()
			assert.Len(t, s.agents, 3)
			require.Len(t, s.hub.posts, 1, "nothing but the reason was sent")
			assert.Contains(t, s.hub.result(t, 0).NotRun, resultFile)
		}
	})
	t.Run("the walker did not use the browser as the member", func(t *testing.T) {
		s := newQAStage(t)
		s.steps = `{"owner":7}`
		s.work()
		require.Len(t, s.agents, 3)
		assert.Contains(t, s.agents[1].GoOn, "not one step as the role member")
		require.Len(t, s.hub.posts, 1, "its word that it walked is not sent")
		assert.Contains(t, s.hub.result(t, 0).NotRun, "role member")
	})
	t.Run("the walker stopped halfway", func(t *testing.T) {
		s := newQAStage(t)
		s.loop.StartAgent = func(ctx context.Context, a *AgentRun) (<-chan error, func(), error) {
			_, stop, err := s.agent(ctx, a)
			done := make(chan error, 1)
			done <- errors.New("over the budget")
			return done, stop, err
		}
		s.work()
		assert.Len(t, s.agents, 1)
		require.Len(t, s.hub.posts, 1)
		assert.Contains(t, s.hub.result(t, 0).NotRun, "over the budget")
	})
	t.Run("400 is the runner's own fault", func(t *testing.T) {
		s := newQAStage(t, hubSays(http.StatusBadRequest, "bad body")).work()
		assert.Len(t, s.agents, 1)
		require.Len(t, s.hub.posts, 2)
		assert.Contains(t, s.hub.result(t, 1).NotRun, "bad body")
	})
}

func TestQAResult_StaleEndsIt(t *testing.T) {
	stale := hubSays(http.StatusConflict, "the contract changed")
	for name, answers := range map[string][]error{
		"at once":            {stale},
		"after a correction": {hubSays(http.StatusUnprocessableEntity, "x"), stale},
		"after a lost one":   {errAway, stale},
		"the run is gone":    {hubSays(http.StatusNotFound, "run not found")},
		"another lease":      {ErrStaleEpoch},
	} {
		t.Run(name, func(t *testing.T) {
			s := newQAStage(t, answers...).work()
			assert.Len(t, s.hub.posts, len(answers), "nothing is sent after it, no notRun either")
			assert.Contains(t, s.reason(), "the round is over")
			s.assertClean()
		})
	}
}

func TestQAResult_LostAnswer(t *testing.T) {
	s := newQAStage(t, errAway, hubSays(http.StatusBadGateway, "restarting"), hubSays(http.StatusTooManyRequests, "slowly")).work()
	require.Len(t, s.hub.posts, 4)
	for _, p := range s.hub.posts {
		assert.Equal(t, s.hub.posts[0], p, "the same bytes")
	}
	assert.Len(t, s.agents, 1)
	assert.Empty(t, s.reason())
}

func TestQAWalk_CancelCleansOnlyItsOwn(t *testing.T) {
	for name, at := range map[string]string{"in the build": "make app", "while the app starts": " up -d --build", "at the sign-in": "--entrypoint browserwalk", "during the walk": ""} {
		t.Run(name, func(t *testing.T) {
			s := newQAStage(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s.on = func(call string) {
				if at != "" && strings.Contains(call, at) {
					cancel()
				}
			}
			if at == "" {
				s.loop.StartAgent = func(context.Context, *AgentRun) (<-chan error, func(), error) {
					done := make(chan error, 1)
					cancel()
					return done, func() { done <- errors.New("stopped") }, nil
				}
			}
			s.loop.work(ctx, s.run)
			assert.Empty(t, s.hub.posts, "a run that was ended tells nothing about the app")
			s.assertClean()
			assert.Equal(t, model.RunCleaned, s.hub.last().State)
		})
	}
}

func TestQAWalk_WhatThisRunnerCannotWalk(t *testing.T) {
	for name, change := range map[string]func(r *proto.Run){
		"no walker": func(r *proto.Run) { r.QA.Model = "codex" },
		"no roles":  func(r *proto.Run) { r.QA.Roles = nil },
		"short sha": func(r *proto.Run) { r.QA.SHA = r.QA.SHA[:39] },
	} {
		t.Run(name, func(t *testing.T) {
			s := newQAStage(t)
			change(s.run)
			s.work()
			require.Len(t, s.hub.posts, 1)
			assert.NotEmpty(t, s.hub.result(t, 0).NotRun)
			assert.Empty(t, s.built)
		})
	}
}

// What the hub picks, this runner can start.
func TestQAWalk_EveryWalkerOfTheHub(t *testing.T) {
	for _, m := range reaction.Walkers {
		r := newQAStage(t).run
		r.QA.Model = m
		assert.NoError(t, checkQAJob(r), m)
	}
}

func TestQAIdentities_FailClosed(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	roles := []model.QARole{{Name: "owner"}, {Name: "member"}}
	owner := browserwalk.SignedIn{Role: "owner", Identity: identity(sha, "u1", "owner")}
	member := func(body string) []browserwalk.SignedIn {
		return []browserwalk.SignedIn{owner, {Role: "member", Identity: body}}
	}
	require.NoError(t, checkIdentities(sha, roles, member(identity(sha, "u2", "member"))))
	for name, c := range map[string]struct {
		said []browserwalk.SignedIn
		why  string
	}{
		"another build":        {member(identity("f"+sha[1:], "u2", "member")), "the role member: the app was built at"},
		"a short commit":       {member(identity(sha[:39], "u2", "member")), "built at"},
		"a commit in capital":  {member(identity(strings.ToUpper(sha), "u2", "member")), "built at"},
		"no commit":            {member(`{"user":"u2","role":"member"}`), "commit is missing"},
		"an empty user":        {member(identity(sha, " ", "member")), "user is missing"},
		"no role":              {member(`{"commit":"` + sha + `","user":"u2"}`), "role is missing"},
		"a commit twice":       {member(`{"commit":"f","user":"u2","role":"member","commit":"` + sha + `"}`), "commit is there twice"},
		"other case":           {member(`{"Commit":"` + sha + `","user":"u2","role":"member"}`), "commit is missing"},
		"a number":             {member(`{"commit":"` + sha + `","user":2,"role":"member"}`), "user is no text"},
		"two objects":          {member(identity(sha, "u2", "member") + `{}`), "more than one"},
		"a login page":         {member("<html>sign in</html>"), "no JSON object"},
		"cut off":              {member(`{"commit":"` + sha + `"`), "no JSON object"},
		"one user":             {member(identity(sha, "u1", "member")), "the roles owner and member are the same user"},
		"swapped":              {[]browserwalk.SignedIn{{Role: "owner", Identity: identity(sha, "u2", "member")}, {Role: "member", Identity: identity(sha, "u1", "owner")}}, "the role owner was signed in as the role"},
		"a stray bracket":      {member(identity(sha, "u2", "member") + "]"), "more than one"},
		"a stray brace":        {member(identity(sha, "u2", "member") + "}"), "more than one"},
		"the last is missing":  {[]browserwalk.SignedIn{owner}, "the role member: the browser answered for 1 of 2 roles"},
		"the first is missing": {[]browserwalk.SignedIn{{Role: "member"}}, "the role owner: the browser answered for 1 of 2 roles"},
		"another order":        {[]browserwalk.SignedIn{{Role: "member"}, owner}, "the role owner"},
		"not signed in":        {[]browserwalk.SignedIn{owner, {Role: "member", Error: "answered 404"}}, "the role member could not sign in: answered 404"},
	} {
		assert.ErrorContains(t, checkIdentities(sha, roles, c.said), c.why, name)
	}
	assert.Error(t, checkIdentities(sha, nil, nil))
}

func TestStatus_ListsTheWalkOnlyWhenItCan(t *testing.T) {
	for name, c := range map[string]struct {
		missing string
		sandbox string
		want    bool
	}{
		"all is there":     {want: true},
		"no Docker":        {missing: "docker"},
		"no browser image": {missing: WalkImage},
		"no agent image":   {missing: AgentImage},
		"another sandbox":  {sandbox: SandboxApple},
	} {
		t.Run(name, func(t *testing.T) {
			d := fakeDoctor(100, nil)
			d.Run = func(_ context.Context, cmd string, args ...string) (string, error) {
				if c.missing != "" && strings.Contains(cmd+" "+strings.Join(args, " "), c.missing) {
					return "", errors.New("not there")
				}
				return "ok", nil
			}
			cfg := &Config{DataDir: t.TempDir(), MaxRuns: 1, AgentSandbox: c.sandbox}
			assert.NotContains(t, Status("1", cfg, nil, d).Pipelines, model.QAPipeline, "nobody has looked yet")
			d.Checks(context.Background(), cfg)
			assert.Equal(t, c.want, slices.Contains(Status("1", cfg, nil, d).Pipelines, model.QAPipeline))
		})
	}
}
