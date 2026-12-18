package github

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery"
)

type recSink struct {
	push []delivery.Push
	prs  []delivery.PullRequest
	iss  []delivery.Issue
	runs []delivery.CheckRun
}

func (r *recSink) Issue(_ context.Context, i delivery.Issue) error {
	r.iss = append(r.iss, i)
	return nil
}

func (r *recSink) CheckRun(_ context.Context, c delivery.CheckRun) error { //nolint:gocritic // matches the Sink interface
	r.runs = append(r.runs, c)
	return nil
}

func (r *recSink) Push(_ context.Context, p delivery.Push) error {
	r.push = append(r.push, p)
	return nil
}

func (r *recSink) PullRequest(_ context.Context, p *delivery.PullRequest) error {
	r.prs = append(r.prs, *p)
	return nil
}

func TestDispatch(t *testing.T) {
	s := &recSink{}
	push := `{"ref":"refs/heads/main","after":"abc","installation":{"id":186286933},"repository":{"full_name":"tggo/iamhero.dev","default_branch":"main"},
	 "commits":[{"id":"abc","message":"feat: x (HERO-99)","url":"https://github.com/c/abc","timestamp":"2026-11-26T21:00:00Z"}]}`
	require.NoError(t, dispatch(context.Background(), s, "push", []byte(push)))
	require.Len(t, s.push, 1)
	assert.Equal(t, "main", s.push[0].DefaultBranch)
	assert.Equal(t, "abc", s.push[0].Commits[0].SHA)
	assert.Equal(t, int64(186286933), s.push[0].Installation)

	pr := `{"action":"closed","installation":{"id":5},"repository":{"full_name":"tggo/iamhero.dev"},"pull_request":{"number":7,"title":"HERO-99","state":"closed","merged":true,
	 "body":"why","user":{"login":"alice"},
	 "merge_commit_sha":"def","html_url":"https://github.com/p/7","head":{"ref":"f/HERO-99"}}}`
	require.NoError(t, dispatch(context.Background(), s, "pull_request", []byte(pr)))
	require.Len(t, s.prs, 1)
	assert.True(t, s.prs[0].Merged)
	assert.Equal(t, int64(5), s.prs[0].Installation)
	assert.Equal(t, "f/HERO-99", s.prs[0].HeadBranch)
	assert.Equal(t, "closed", s.prs[0].Action)
	assert.Equal(t, "alice", s.prs[0].Author)
	assert.Equal(t, "why", s.prs[0].Body)

	is := `{"action":"opened","installation":{"id":5},"repository":{"full_name":"tggo/iamhero.dev"},
	 "issue":{"number":3,"title":"Crash","body":"steps","html_url":"https://github.com/i/3","user":{"login":"bob"}}}`
	require.NoError(t, dispatch(context.Background(), s, "issues", []byte(is)))
	require.Len(t, s.iss, 1)
	assert.Equal(t, delivery.Issue{Installation: 5, Action: "opened", Repo: "tggo/iamhero.dev", Number: 3, Title: "Crash", Body: "steps", URL: "https://github.com/i/3", Author: "bob"}, s.iss[0])

	require.NoError(t, dispatch(context.Background(), s, "star", []byte(`{}`)), "other events are ignored")
}

func TestDispatch_CheckRun(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef01234567"
	run := func(action, name, headSHA, conclusion string) []byte {
		return []byte(`{"action":"` + action + `","installation":{"id":5},"repository":{"full_name":"tggo/iamhero.dev"},
		 "check_run":{"name":"` + name + `","head_sha":"` + headSHA + `","conclusion":"` + conclusion + `","app":{"id":15368},"html_url":"https://github.com/tggo/iamhero.dev/runs/9","completed_at":"2026-12-01T10:00:00Z"}}`)
	}
	s := &recSink{}
	require.NoError(t, dispatch(context.Background(), s, "check_run", run("completed", "build / test", sha, "success")))
	require.Len(t, s.runs, 1)
	assert.Equal(t, delivery.CheckRun{
		Installation: 5, Repo: "tggo/iamhero.dev", Name: "build / test", SHA: sha, Conclusion: "success", AppID: 15368,
		URL: "https://github.com/tggo/iamhero.dev/runs/9", At: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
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
		s = &recSink{}
		require.NoError(t, dispatch(context.Background(), s, "check_run", body), name)
		assert.Empty(t, s.runs, name)
	}
	require.Error(t, dispatch(context.Background(), &recSink{}, "check_run", []byte(`{`)))
}
