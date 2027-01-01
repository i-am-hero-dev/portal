package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"iamhero.dev/internal/runner/model"
)

// plainPush is a push of one branch and nothing else: no force, no second
// command. Only one that names both sides in full is allowed: a short name is
// looked up in config and refs that the agent can write, and may be main there.
var plainPush = regexp.MustCompile(`^git (?:-C ([A-Za-z0-9/._-]+) )?push (?:-u |--set-upstream )?origin ([A-Za-z0-9/_:-]+)$`)

var plainPath = regexp.MustCompile(`^[A-Za-z0-9/._-]+$`)

// githubAddress is an address that git itself takes for GitHub. Anything else
// can be a folder of that name or a host from an ssh config.
var githubAddress = regexp.MustCompile(`^(?:https://github\.com/|git@github\.com:|ssh://git@github\.com/)([A-Za-z0-9._-]+/[A-Za-z0-9._-]+?)(?:\.git)?$`)

// runInstead starts the reason of a denial that names the command to run.
const runInstead = "run exactly this instead: "

// ownPush decides the push of the task's own branch without a model: allowed
// when it goes to a repo of the task and changes no guarded file. The runner
// itself does not push such a change either (guardedChanges), so a terminal is
// no way around that. The agent can write the repo it pushes from, so nothing
// there is believed: what the branch changes is compared with GitHub's default
// branch, and config or a hook that could turn the push into something else
// leaves it to the owner. ok is false for every other command.
func (j *judge) ownPush(ctx context.Context, c *judgeCase) (v verdict, ok bool) {
	if c.Tool != "Bash" || c.TaskBranch == "" {
		return verdict{}, false
	}
	var in struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(c.Input, &in) != nil {
		return verdict{}, false
	}
	m := plainPush.FindStringSubmatch(strings.TrimSpace(in.Command))
	full := headRefs + c.TaskBranch + ":" + headRefs + c.TaskBranch
	if m == nil || (m[2] != c.TaskBranch && m[2] != full) {
		return verdict{}, false
	}
	dir := m[1]
	if dir == "" {
		dir = c.Cwd
	}
	if m[2] != full {
		if dir == "" {
			dir = c.Folder
		}
		if _, _, inside := within(c.Folder, dir); !inside || !plainPath.MatchString(dir) {
			return verdict{}, false
		}
		return verdict{Decision: model.Deny, Reason: runInstead + "git -C " + dir + " push origin " + full}, true
	}
	folder, dir, inside := within(c.Folder, dir)
	if !inside {
		return verdict{}, false // also when nobody said where the command runs
	}
	ctx, cancel := context.WithTimeout(ctx, judgeTime)
	defer cancel()
	note, err := j.checkPush(ctx, c, folder, dir)
	if err != nil {
		return verdict{Decision: judgeAsk, Reason: err.Error()}, true
	}
	return verdict{Decision: model.Allow, Reason: strings.TrimSuffix("a push of the task's own branch. "+note, ". ")}, true
}

// checkPush returns why the owner has to look at the push, or what to know about one
// that is fine. The config comes first: the calls after it use origin.
func (j *judge) checkPush(ctx context.Context, c *judgeCase, folder, dir string) (string, error) {
	if err := plainPushConfig(ctx, folder, dir); err != nil {
		return "", err
	}
	if shallow, err := Git(ctx, dir, "rev-parse", "--is-shallow-repository"); err != nil || shallow != "false" {
		return "", errors.New("the clone does not have the whole history")
	}
	if !pushesTo(ctx, dir, c.Repos) {
		return "", errors.New("origin is not known as a repo of the task's project")
	}
	tip := j.DefaultTip
	if tip == nil {
		tip = githubDefault
	}
	base, err := tip(ctx, dir)
	if err != nil {
		return "", errors.New("the default branch cannot be read from GitHub, so what the branch changes is not known")
	}
	hits, err := guardedChanges(ctx, dir, base, c.TaskBranch)
	if err != nil {
		return "", errors.New("the changed files of the branch cannot be read")
	}
	if len(hits.blocked) > 0 {
		return "", errors.New("the branch changes " + shownPaths(hits.blocked) + " (CI, recipe, agent settings or CODEOWNERS)")
	}
	return hits.note(), nil
}

// within resolves the links of both folders and tells whether dir is in folder.
func within(folder, dir string) (root, at string, ok bool) {
	if !filepath.IsAbs(folder) || !filepath.IsAbs(dir) {
		return "", "", false
	}
	root, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return "", "", false
	}
	if at, err = filepath.EvalSymlinks(dir); err != nil {
		return "", "", false
	}
	rel, err := filepath.Rel(root, at)
	return root, at, err == nil && filepath.IsLocal(rel)
}

// pushesTo reports whether every address that origin is pushed to is one of the
// repos on GitHub.
func pushesTo(ctx context.Context, dir string, repos []string) bool {
	urls, err := Git(ctx, dir, "remote", "get-url", "--push", "--all", "origin")
	if err != nil || urls == "" {
		return false
	}
	for url := range strings.SplitSeq(urls, "\n") {
		m := githubAddress.FindStringSubmatch(url)
		if m == nil || !slices.ContainsFunc(repos, func(repo string) bool { return strings.EqualFold(repo, m[1]) }) {
			return false
		}
	}
	return true
}

// githubDefault asks origin itself for the last commit of its default branch
// and fetches it when it is missing. No local ref is read or written.
func githubDefault(ctx context.Context, dir string) (string, error) {
	out, err := GitEnv(ctx, dir, ghCredentials(), "ls-remote", "origin", "HEAD")
	if err != nil {
		return "", err
	}
	sha, _, _ := strings.Cut(out, "\t")
	if !fullSHA.MatchString(sha) {
		return "", errors.New("origin names no default branch")
	}
	if _, err = Git(ctx, dir, "cat-file", "-e", sha+"^{commit}"); err != nil {
		_, err = GitEnv(ctx, dir, ghCredentials(), "-c", "gc.auto=0", "-c", "maintenance.auto=false", "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "origin", sha)
	}
	return sha, err
}
