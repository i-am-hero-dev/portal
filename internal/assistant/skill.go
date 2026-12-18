// Package assistant — skill.go loads the instructions of a skill from its
// GitHub repo (i-am-hero-dev/skill-<name>) for a chat that runs it, such as
// the project goals interview (skill-prd). The repos are private, so the
// files are read with a short-lived read token of the iamhero GitHub App.
// A skill is platform content, the same for every tenant, so one token and
// one cached copy serve all of them.
package assistant

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// ReadTokener mints a read-only token for one platform repo (the GitHub
// App client, PlatformReadToken).
type ReadTokener interface {
	PlatformReadToken(ctx context.Context, owner, name string) (string, time.Time, error)
}

// SkillSource returns the full text of a skill.
type SkillSource interface {
	SkillText(ctx context.Context) (string, error)
}

// ErrSkillUnavailable is what the owner sees when the skill cannot be read;
// the cause goes to the log of the caller.
var ErrSkillUnavailable = errx.Conflict("the interview skill could not be loaded from GitHub; try again in a minute")

// skillCacheTTL keeps a fetched skill for a while: a chat turn should not
// cost two GitHub calls, and a pushed change still shows up within minutes.
const skillCacheTTL = 10 * time.Minute

// skillFailTTL holds a failure for a short while, so a broken token or repo
// does not cost three GitHub calls on every turn of every chat.
const skillFailTTL = time.Minute

// maxSkillFileBytes bounds one file; skills are short markdown.
const maxSkillFileBytes = 64 << 10

// GitHubSkill reads fixed files of one skill repo through the GitHub API.
type GitHubSkill struct {
	tokens ReadTokener
	owner  string
	repo   string
	files  []string
	apiURL string
	client *http.Client
	// now is the clock; tests move it to expire the cache.
	now func() time.Time

	// mu guards the cached result; turns of many chats read it at once.
	mu      sync.Mutex
	text    string
	at      time.Time
	failErr error
	failAt  time.Time
}

// NewGitHubSkill reads files (e.g. SKILL.md, template.md) of owner/repo.
func NewGitHubSkill(tokens ReadTokener, owner, repo string, files ...string) *GitHubSkill {
	return &GitHubSkill{
		tokens: tokens, owner: owner, repo: repo, files: files,
		apiURL: "https://api.github.com", client: &http.Client{Timeout: 15 * time.Second},
		now: utc.Now,
	}
}

// WithAPIURL points the source at another API (tests).
func (g *GitHubSkill) WithAPIURL(u string) *GitHubSkill {
	g.apiURL = strings.TrimRight(u, "/")
	return g
}

// SkillText returns the files joined, each under a "=== name ===" line.
// A failure is remembered for skillFailTTL and returned as is (wrapped
// ErrSkillUnavailable for the owner, the cause kept for the log).
func (g *GitHubSkill) SkillText(ctx context.Context) (string, error) {
	g.mu.Lock()
	now := g.now()
	if g.text != "" && now.Sub(g.at) < skillCacheTTL {
		defer g.mu.Unlock()
		return g.text, nil
	}
	if g.failErr != nil && now.Sub(g.failAt) < skillFailTTL {
		defer g.mu.Unlock()
		return "", g.failErr
	}
	g.mu.Unlock()
	text, err := g.load(ctx)
	g.mu.Lock()
	defer g.mu.Unlock()
	if err != nil && ctx.Err() != nil {
		return "", err // the caller went away; not a fault of GitHub
	}
	if err != nil {
		g.failErr, g.failAt = fmt.Errorf("%w: %w", ErrSkillUnavailable, err), g.now()
		return "", g.failErr
	}
	g.text, g.at, g.failErr = text, g.now(), nil
	return text, nil
}

func (g *GitHubSkill) load(ctx context.Context) (string, error) {
	token, _, err := g.tokens.PlatformReadToken(ctx, g.owner, g.repo)
	if err != nil {
		return "", fmt.Errorf("read token for %s/%s: %w", g.owner, g.repo, err)
	}
	var b strings.Builder
	for _, f := range g.files {
		body, ferr := g.fetch(ctx, token, f)
		if ferr != nil {
			return "", ferr
		}
		fmt.Fprintf(&b, "=== %s ===\n%s\n\n", f, strings.TrimSpace(body))
	}
	return b.String(), nil
}

func (g *GitHubSkill) fetch(ctx context.Context, token, file string) (string, error) {
	u := g.apiURL + "/repos/" + g.owner + "/" + g.repo + "/contents/" + file
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return "", fmt.Errorf("skill request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github.raw")
	resp, err := g.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch skill %s: %w", file, err)
	}
	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // read-only body
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetch skill %s: github answered %d", file, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSkillFileBytes+1))
	if err != nil {
		return "", fmt.Errorf("read skill %s: %w", file, err)
	}
	if len(data) > maxSkillFileBytes {
		return "", errors.New("skill file " + file + " is too large")
	}
	return string(data), nil
}
