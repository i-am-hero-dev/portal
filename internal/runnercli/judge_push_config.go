package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// harmlessConfig are the settings of a repo that cannot change where a push of
// a named branch goes, what it sends or what it runs. Any other one may:
// remote.origin.push, push.followTags, core.sshCommand, url.*.insteadOf, an
// include. New settings of git are therefore unknown until somebody adds them.
var harmlessConfig = regexp.MustCompile(`^(?:` + strings.Join([]string{
	`core\.(?:repositoryformatversion|filemode|bare|logallrefupdates|ignorecase|precomposeunicode|symlinks|autocrlf|eol|safecrlf|hookspath)`,
	`extensions\.(?:worktreeconfig|objectformat|refstorage)`,
	`remote\.[^\n]+\.(?:url|fetch|tagopt|prune|gh-resolved)`,
	`branch\.[^\n]+\.[a-z0-9-]+`,
	`(?:user|merge|diff|rerere|pull|color|init|commit|rebase)\.[^\n]+`,
	`push\.(?:default|autosetupremote)`,
	`submodule\.[^\n]+\.(?:url|active)`,
	`lfs\.[^\n]+\.access`,
}, "|") + `)$`)

// pushHooks are the hooks that git runs for a push.
var pushHooks = []string{"pre-push", "reference-transaction"}

// plainPushConfig refuses a repo whose own config or hooks could make a push
// something else than its command says. The owner's global config is trusted.
func plainPushConfig(ctx context.Context, folder, dir string) error {
	raw, err := gitRun(ctx, dir, nil, []string{"config", "--list", "--show-scope", "--includes", "--name-only", "-z"})
	if err != nil {
		return errors.New("the git config of the folder cannot be read")
	}
	ownHooks := false
	parts := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
	for i := 0; i+1 < len(parts); i += 2 {
		scope, key := parts[i], parts[i+1]
		if scope == "command" {
			continue // the flags of Git
		}
		if !harmlessConfig.MatchString(key) {
			return fmt.Errorf("the repo's git config sets %q, which can change what a push does", key)
		}
		ownHooks = ownHooks || key == "core.hookspath"
	}
	return noPushHook(ctx, folder, dir, ownHooks)
}

// noPushHook refuses a repo with a hook for pushes: the agent may have written
// it. Only a folder that the owner's global config names is trusted, but its
// hooks often call the ones of the repo, so those must not be there either.
func noPushHook(ctx context.Context, folder, dir string, ownHooks bool) error {
	common, err := Git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return errNoHooks
	}
	top, err := agentsGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return errNoHooks
	}
	for _, name := range pushHooks {
		// The path is used just as git says it: a space at its end or a ".."
		// after a link would name another file once it is tidied up.
		file, err := agentsGit(ctx, top, "rev-parse", "--git-path", "hooks/"+name)
		if err != nil {
			return errNoHooks
		}
		files := []string{common + "/hooks/" + name}
		switch {
		case !filepath.IsAbs(file):
			files = append(files, top+"/"+file)
		case ownHooks || !outside(folder, filepath.Dir(file)):
			files = append(files, file)
		}
		for _, f := range files {
			if _, err = os.Lstat(f); !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("the push would run the git hook %s of the repo", name)
			}
		}
	}
	return nil
}

var errNoHooks = errors.New("the git hooks of the folder cannot be found")

func outside(folder, at string) bool {
	if real, err := filepath.EvalSymlinks(at); err == nil {
		at = real
	}
	rel, err := filepath.Rel(folder, at)
	return err == nil && !filepath.IsLocal(rel)
}

// agentsGit is git as the agent starts it. Git() switches hooks off and hides
// the global config, so where the hooks are is asked without it. Only for
// rev-parse, which runs no program. The answer loses its line end, nothing else.
func agentsGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // fixed arguments
	cmd.Dir, cmd.Env = dir, cleanGitEnv(os.Environ())
	out, err := cmd.Output()
	return strings.TrimSuffix(string(out), "\n"), err
}
