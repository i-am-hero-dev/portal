package assistant

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeReadTokens struct {
	mu    sync.Mutex
	calls int
	err   error
}

func (f *fakeReadTokens) PlatformReadToken(_ context.Context, _, _ string) (string, time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return "tok", time.Time{}, f.err
}

func TestGitHubSkill_FetchesFilesAndCaches(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		assert.Equal(t, "Bearer tok", r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/repos/acme/skill-prd/contents/SKILL.md":
			_, _ = w.Write([]byte("interview rules\n"))
		case "/repos/acme/skill-prd/contents/template.md":
			_, _ = w.Write([]byte("## Why it exists"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	tokens := &fakeReadTokens{}
	g := NewGitHubSkill(tokens, "acme", "skill-prd", "SKILL.md", "template.md").WithAPIURL(srv.URL)

	text, err := g.SkillText(context.Background())
	require.NoError(t, err)
	assert.Contains(t, text, "=== SKILL.md ===\ninterview rules")
	assert.Contains(t, text, "=== template.md ===\n## Why it exists")

	_, err = g.SkillText(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 2, hits, "the second call is served from the cache")
	assert.Equal(t, 1, tokens.calls)
}

func TestGitHubSkill_Errors(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	_, err := NewGitHubSkill(&fakeReadTokens{}, "acme", "skill-prd", "SKILL.md").WithAPIURL(srv.URL).SkillText(context.Background())
	require.ErrorContains(t, err, "github answered 404")

	_, err = NewGitHubSkill(&fakeReadTokens{err: errors.New("no access")}, "acme", "skill-prd", "SKILL.md").SkillText(context.Background())
	require.ErrorContains(t, err, "no access")
}

// A failure is remembered for a minute (no GitHub calls on every turn) and
// shown to the owner as ErrSkillUnavailable; after that it is tried again.
func TestGitHubSkill_FailureIsCachedBriefly(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	tokens := &fakeReadTokens{err: errors.New("no access")}
	g := NewGitHubSkill(tokens, "acme", "skill-prd", "SKILL.md")
	g.now = func() time.Time { return now }
	_, err := g.SkillText(context.Background())
	require.ErrorIs(t, err, ErrSkillUnavailable)
	_, err = g.SkillText(context.Background())
	require.ErrorIs(t, err, ErrSkillUnavailable)
	assert.Equal(t, 1, tokens.calls)
	now = now.Add(2 * time.Minute)
	_, _ = g.SkillText(context.Background()) //nolint:errcheck // only the call count matters
	assert.Equal(t, 2, tokens.calls)
}

// One cached copy serves every caller; concurrent reads are safe (-race).
func TestGitHubSkill_ConcurrentReads(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("rules"))
	}))
	defer srv.Close()
	g := NewGitHubSkill(&fakeReadTokens{}, "acme", "skill-prd", "SKILL.md").WithAPIURL(srv.URL)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			text, err := g.SkillText(context.Background())
			assert.NoError(t, err)
			assert.Contains(t, text, "rules")
		}()
	}
	wg.Wait()
}
