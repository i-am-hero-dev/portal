package assistant

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeReadTokens struct{ err error }

func (f *fakeReadTokens) PlatformReadToken(_ context.Context, _, _ string) (string, time.Time, error) {
	return "tok", time.Time{}, f.err
}

// The text is whole or there is none: the files in the order they were named, and an error
// when any one of them cannot be read.
func TestGitHubSkill_JoinsTheFiles(t *testing.T) {
	files := map[string]string{"SKILL.md": "interview rules\n", "template.md": "## Why it exists"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer tok", r.Header.Get("Authorization"))
		dir, file := path.Split(r.URL.Path)
		body, ok := files[file]
		if dir != "/repos/acme/skill-prd/contents/" || !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	g := NewGitHubSkill(&fakeReadTokens{}, "acme", "skill-prd", "SKILL.md", "template.md").WithAPIURL(srv.URL)

	text, err := g.SkillText(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "=== SKILL.md ===\ninterview rules\n\n=== template.md ===\n## Why it exists\n\n", text)

	delete(files, "template.md")
	text, err = g.SkillText(context.Background())
	require.ErrorContains(t, err, "fetch skill template.md: github answered 404")
	assert.Empty(t, text)
}

func TestGitHubSkill_Errors(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	_, err := NewGitHubSkill(&fakeReadTokens{}, "acme", "skill-prd", "SKILL.md").WithAPIURL(srv.URL).SkillText(context.Background())
	require.ErrorContains(t, err, "github answered 404")

	_, err = NewGitHubSkill(&fakeReadTokens{err: errors.New("no access")}, "acme", "skill-prd", "SKILL.md").SkillText(context.Background())
	require.ErrorContains(t, err, "no access")
}
