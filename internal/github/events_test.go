package github

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/github/mocks"
)

// received is what came out of the deliveries.
type received struct {
	push []delivery.Push
	prs  []delivery.PullRequest
	iss  []delivery.Issue
	runs []delivery.CheckRun
}

func (r *received) issue(_ context.Context, i delivery.Issue) error {
	r.iss = append(r.iss, i)
	return nil
}

func (r *received) checkRun(_ context.Context, c delivery.CheckRun) error { //nolint:gocritic // matches the Sink interface
	r.runs = append(r.runs, c)
	return nil
}

func (r *received) pushed(_ context.Context, p *delivery.Push) error {
	r.push = append(r.push, *p)
	return nil
}

func (r *received) pullRequest(_ context.Context, p *delivery.PullRequest) error {
	r.prs = append(r.prs, *p)
	return nil
}

// sink takes the events and keeps them in r.
func (r *received) sink(t *testing.T) *mocks.Sink {
	sink := mocks.NewSink(t)
	sink.EXPECT().Issue(mock.Anything, mock.Anything).RunAndReturn(r.issue).Maybe()
	sink.EXPECT().CheckRun(mock.Anything, mock.Anything).RunAndReturn(r.checkRun).Maybe()
	sink.EXPECT().Push(mock.Anything, mock.Anything).RunAndReturn(r.pushed).Maybe()
	sink.EXPECT().PullRequest(mock.Anything, mock.Anything).RunAndReturn(r.pullRequest).Maybe()
	return sink
}

func TestDispatch(t *testing.T) {
	s := &received{}
	push := `{"ref":"refs/heads/main","before":"0a0","forced":true,"after":"abc","installation":{"id":10000002},"repository":{"full_name":"alice/portal","default_branch":"main"},
	 "commits":[{"id":"abc","message":"feat: x (HERO-99)","url":"https://github.com/c/abc","timestamp":"2026-11-26T21:00:00Z"},
	 {"id":"old","distinct":false},{"id":"new","distinct":true}]}`
	require.NoError(t, dispatch(context.Background(), s.sink(t), "push", []byte(push)))
	require.Len(t, s.push, 1)
	assert.Equal(t, "main", s.push[0].DefaultBranch)
	assert.Equal(t, "0a0", s.push[0].Before)
	assert.True(t, s.push[0].Forced)
	assert.Empty(t, headBefore("0000000000000000000000000000000000000000"), "a new branch")
	assert.Equal(t, "abc", s.push[0].Commits[0].SHA)
	assert.Equal(t, int64(10000002), s.push[0].Installation)
	require.Len(t, s.push[0].Commits, 3)
	assert.False(t, s.push[0].Commits[0].Known, "a payload that does not say")
	assert.True(t, s.push[0].Commits[1].Known, "pushed before, on another branch")
	assert.False(t, s.push[0].Commits[2].Known)

	pr := `{"action":"closed","installation":{"id":5},"repository":{"full_name":"alice/portal","default_branch":"main"},"pull_request":{"number":7,"title":"HERO-99","state":"closed","merged":true,
	 "body":"why","user":{"login":"bob"},
	 "merge_commit_sha":"def","html_url":"https://github.com/p/7","head":{"ref":"f/HERO-99","sha":"abc"},"base":{"ref":"next", "sha": "basecommit"}}}`
	require.NoError(t, dispatch(context.Background(), s.sink(t), "pull_request", []byte(pr)))
	require.Len(t, s.prs, 1)
	assert.True(t, s.prs[0].Merged)
	assert.Equal(t, int64(5), s.prs[0].Installation)
	assert.Equal(t, "f/HERO-99", s.prs[0].HeadBranch)
	assert.Equal(t, "abc", s.prs[0].HeadSHA)
	assert.Equal(t, "next", s.prs[0].BaseBranch)
	assert.Equal(t, "basecommit", s.prs[0].BaseSHA)
	assert.Equal(t, "main", s.prs[0].DefaultBranch)
	assert.Equal(t, "closed", s.prs[0].Action)
	assert.Equal(t, "bob", s.prs[0].Author)
	assert.Equal(t, "why", s.prs[0].Body)

	require.NoError(t, dispatch(context.Background(), s.sink(t), "pull_request", []byte(`{"action":"synchronize","before":"aaa","after":"abc","repository":{"full_name":"Alice/portal"},"pull_request":{"number":7,"head":{"repo":{"full_name":"alice/portal"}}}}`)))
	assert.Equal(t, "aaa", s.prs[1].Before)
	assert.False(t, s.prs[1].Fork)
	assert.True(t, s.prs[0].Fork, "the repo of the branch is gone or another one")

	is := `{"action":"opened","installation":{"id":5},"repository":{"full_name":"alice/portal"},
	 "issue":{"number":3,"title":"Crash","body":"steps","html_url":"https://github.com/i/3","user":{"login":"bob"}}}`
	require.NoError(t, dispatch(context.Background(), s.sink(t), "issues", []byte(is)))
	require.Len(t, s.iss, 1)
	assert.Equal(t, delivery.Issue{Installation: 5, Action: "opened", Repo: "alice/portal", Number: 3, Title: "Crash", Body: "steps", URL: "https://github.com/i/3", Author: "bob"}, s.iss[0])

	require.NoError(t, dispatch(context.Background(), s.sink(t), "star", []byte(`{}`)), "other events are ignored")
}

func TestDispatch_CheckRun(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef01234567"
	run := func(action, name, headSHA, conclusion string) []byte {
		return []byte(`{"action":"` + action + `","installation":{"id":5},"repository":{"full_name":"alice/portal"},
		 "check_run":{"name":"` + name + `","head_sha":"` + headSHA + `","conclusion":"` + conclusion + `","app":{"id":15368},"html_url":"https://github.com/alice/portal/runs/9","completed_at":"2026-12-01T10:00:00Z"}}`)
	}
	s := &received{}
	require.NoError(t, dispatch(context.Background(), s.sink(t), "check_run", run("completed", "build / test", sha, "success")))
	require.Len(t, s.runs, 1)
	assert.Equal(t, delivery.CheckRun{
		Installation: 5, Repo: "alice/portal", Name: "build / test", SHA: sha, Conclusion: "success", AppID: 15368,
		URL: "https://github.com/alice/portal/runs/9", At: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
	}, s.runs[0])

	for name, body := range map[string][]byte{
		"created action":  run("created", "x", sha, ""),
		"short sha":       run("completed", "x", "abc123", "success"),
		"uppercase sha":   run("completed", "x", "0123456789ABCDEF0123456789ABCDEF01234567", "success"),
		"sha with option": run("completed", "x", sha[:39]+"; rm", "success"),
		"empty name":      run("completed", "", sha, "success"),
		"name too long":   run("completed", strings.Repeat("n", 101), sha, "success"),
		"no conclusion":   run("completed", "x", sha, ""),
	} {
		s = &received{}
		require.NoError(t, dispatch(context.Background(), s.sink(t), "check_run", body), name)
		assert.Empty(t, s.runs, name)
	}
	require.Error(t, dispatch(context.Background(), (&received{}).sink(t), "check_run", []byte(`{`)))
}
