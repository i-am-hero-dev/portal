package runnercli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	agentmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/runner/model"
)

// RepoAdd binds the checkout at path to its repo (from `origin`), so runs
// of tasks tagged repo:<owner>/<name> are made from it. Only the remote is
// read; nothing in the checkout changes. The hub only hands out repos that
// belong to the task's project (HERO-164), so binding a repo no project
// uses is harmless: it is simply never asked for.
func RepoAdd(ctx context.Context, w io.Writer, path string) error {
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("path: %w", err)
	}
	top, err := Git(ctx, abs, "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("%s is not a git checkout: %w", abs, err)
	}
	if common, cerr := Git(ctx, top, "rev-parse", "--git-common-dir"); cerr == nil && filepath.Base(common) != ".git" {
		return fmt.Errorf("%s is a linked worktree; bind the main checkout", top)
	}
	remote, err := Git(ctx, top, "config", "--get", "remote.origin.url")
	if err != nil {
		return fmt.Errorf("%s has no origin remote: %w", top, err)
	}
	name := RepoNameFromRemote(remote)
	if !validRepoName(name) {
		return fmt.Errorf("cannot tell owner/name from origin %q", remote)
	}
	if cfg.Repos == nil {
		cfg.Repos = map[string]string{}
	}
	cfg.Repos[name] = top
	if err := SaveConfig(cfg); err != nil {
		return err
	}
	fmt.Fprintf(w, "bound %s → %s\n", name, top)
	return nil
}

// RepoList prints the bound repos.
func RepoList(w io.Writer) error {
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}
	names := make([]string, 0, len(cfg.Repos))
	for n := range cfg.Repos {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(w, "%-40s %s\n", n, cfg.Repos[n])
	}
	if len(names) == 0 {
		fmt.Fprintln(w, "no repos bound: iamhero repo add <path to a checkout>")
	}
	return nil
}

// RepoNameFromRemote turns any form of a remote URL into owner/name, the
// same way the hub normalises project repos (agentevent NormalizeRemote).
func RepoNameFromRemote(remote string) string {
	_, path, ok := strings.Cut(agentmodel.NormalizeRemote(remote), "/")
	if !ok {
		return ""
	}
	return path
}

// checkouts lists the bound checkouts for the hub, a linked one by both paths.
func (c *Config) checkouts() []model.Checkout {
	var out []model.Checkout
	for _, repo := range slices.Sorted(maps.Keys(c.Repos)) {
		dir := filepath.Clean(c.Repos[repo])
		out = append(out, model.Checkout{Repo: repo, Folder: dir})
		if real, err := filepath.EvalSymlinks(dir); err == nil && real != dir {
			out = append(out, model.Checkout{Repo: repo, Folder: real})
		}
	}
	return out
}

// errNotBound is a run naming a repo this machine has no checkout of.
var errNotBound = errors.New("not bound on this machine")

// checkout returns the bound checkout of repo, checking it still exists.
func (c *Config) checkout(repo string) (string, error) {
	p, ok := c.Repos[strings.ToLower(repo)]
	if !ok {
		for k, v := range c.Repos { // bindings are stored as origin spells them
			if strings.EqualFold(k, repo) {
				p, ok = v, true
			}
		}
	}
	if !ok {
		return "", fmt.Errorf("repo %s %w: run iamhero repo add <checkout>", repo, errNotBound)
	}
	if st, err := os.Stat(filepath.Join(p, ".git")); err != nil || !st.IsDir() {
		return "", fmt.Errorf("checkout of %s at %s is gone", repo, p)
	}
	return p, nil
}
