// Package assistant — skill.go loads the instructions of a skill from its
// GitHub repo (i-am-hero-dev/skill-<name>) for a chat that runs it, such as
// the project goals interview (skill-prd). The repos are private, so the
// files are read with a short-lived read token of the iamhero GitHub App.
// Only the waiter reads them, to refresh the stored copy (StoredSkill); a
// chat turn never does. A skill is platform content, the same for every
// tenant, so one copy serves all of them.
package assistant

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"iamhero.dev/pkg/errx"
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

// What the owner sees when a turn has no skill text; the cause goes to the
// log of the caller.
var (
	// ErrSkillNotLoaded: nothing is stored yet.
	ErrSkillNotLoaded = errx.Conflict("the interview skill is not loaded yet; try again in a few minutes")
	// ErrSkillUnavailable: the stored copy could not be read.
	ErrSkillUnavailable = errx.Conflict("the interview skill is unavailable; try again later")
)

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
}

// NewGitHubSkill reads files (e.g. SKILL.md, template.md) of owner/repo.
func NewGitHubSkill(tokens ReadTokener, owner, repo string, files ...string) *GitHubSkill {
	return &GitHubSkill{
		tokens: tokens, owner: owner, repo: repo, files: files,
		apiURL: "https://api.github.com", client: &http.Client{Timeout: 15 * time.Second},
	}
}

// WithAPIURL points the source at another API (tests).
func (g *GitHubSkill) WithAPIURL(u string) *GitHubSkill {
	g.apiURL = strings.TrimRight(u, "/")
	return g
}

// SkillText reads the files from GitHub and returns them joined, each under a
// "=== name ===" line. Nothing is cached: a retry after a failure reads again.
func (g *GitHubSkill) SkillText(ctx context.Context) (string, error) {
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
