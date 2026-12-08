package runnercli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Every git call the runner makes on the host goes through Git. A run
// folder may have been written by an agent (in auto mode, inside a
// container), so its .git/config can name programs git would run on the
// host: core.fsmonitor, core.hooksPath, filters, include.path. These
// flags switch the executable ones off for every call (plan review of
// HERO-152, HERO-157):
//
//	core.fsmonitor=false      no fsmonitor program
//	core.hooksPath=/dev/null  no hooks
//	protocol.ext.allow=never  no ext:: transports
//
// and the environment drops the user's global and system config, so only
// the repository's own config and these flags apply. Filters (clean/smudge)
// configured in a repo still run on checkout; the runner never checks out
// in an agent-written repo on the host (auto runs are fetched, HERO-158).
var safeFlags = []string{
	"-c", "core.fsmonitor=false",
	"-c", "core.hooksPath=/dev/null",
	"-c", "protocol.ext.allow=never",
}

// Names that come from the hub are checked before they reach git.
var (
	taskKeyRe  = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,9}-[0-9]{1,7}$`)
	repoNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}/[A-Za-z0-9_.-]{1,100}$`)
)

// validRepoName reports whether s is owner/name with parts that are safe in
// a path and a URL: the pattern allows dots, so "." and ".." (which climb out
// of a folder) are refused here explicitly (HERO-216).
func validRepoName(s string) bool {
	if !repoNameRe.MatchString(s) {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

// gitTimeout bounds one git call (worktree add on a large repo included).
const gitTimeout = 2 * time.Minute

// Git runs git in dir with the safe flags and returns trimmed stdout.
func Git(ctx context.Context, dir string, args ...string) (string, error) {
	return GitEnv(ctx, dir, nil, args...)
}

// GitEnv is Git with extra environment, e.g. GIT_CONFIG_COUNT/KEY/VALUE
// for a push token: config given that way never shows up in the process
// list, unlike -c on the command line.
func GitEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	out, err := gitRun(ctx, dir, env, args)
	return strings.TrimSpace(string(out)), err
}

// errOutputTooLarge: git printed more than the caller allowed.
var errOutputTooLarge = errors.New("git output is over the limit")

// gitBytes is Git returning stdout untouched (binary output, e.g. archive),
// at most limit bytes: git is stopped as soon as it prints more, so a huge
// archive is never held in memory (HERO-219).
func gitBytes(ctx context.Context, dir string, limit int64, args ...string) ([]byte, error) {
	return gitRunLimited(ctx, dir, nil, args, limit)
}

func gitRun(ctx context.Context, dir string, env, args []string) ([]byte, error) {
	return gitRunLimited(ctx, dir, env, args, 0)
}

// limitWriter keeps up to limit bytes and fails the write beyond that, which
// makes os/exec close the pipe and git stop (SIGPIPE).
type limitWriter struct {
	buf      bytes.Buffer
	limit    int64
	exceeded bool
}

func (w *limitWriter) Write(p []byte) (int, error) {
	if w.limit > 0 && int64(w.buf.Len()+len(p)) > w.limit {
		w.exceeded = true
		return 0, errOutputTooLarge
	}
	return w.buf.Write(p)
}

// gitRunLimited runs git; limit > 0 caps stdout (0 = no cap).
func gitRunLimited(ctx context.Context, dir string, env, args []string, limit int64) ([]byte, error) {
	for _, a := range args {
		if strings.HasPrefix(a, "--upload-pack") || strings.HasPrefix(a, "--receive-pack") || strings.HasPrefix(a, "--exec") || strings.HasPrefix(a, "--remote") {
			return nil, fmt.Errorf("git: refusing argument %q", a)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	full := append(append([]string{}, safeFlags...), args...)
	cmd := exec.CommandContext(ctx, "git", full...) //nolint:gosec // fixed binary, checked arguments
	cmd.Dir = dir
	cmd.Env = append(cleanGitEnv(os.Environ()),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0",
	)
	cmd.Env = append(cmd.Env, env...)
	stdout := &limitWriter{limit: limit}
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = stdout, &stderr
	if err := cmd.Run(); err != nil {
		if stdout.exceeded {
			return nil, fmt.Errorf("git %s: %w (over %d bytes)", strings.Join(args, " "), errOutputTooLarge, limit)
		}
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.buf.Bytes(), nil
}

// inheritedGitVars are repository-selecting or config-injecting variables
// of the host's own environment. Left in, GIT_DIR / GIT_WORK_TREE would point
// every call at another repository and GIT_CONFIG_PARAMETERS / GIT_CONFIG_COUNT
// would add config the safe flags did not choose. Callers that need config
// pass it through env, which is appended after this filter (HERO-216).
func cleanGitEnv(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		switch {
		case name == "GIT_DIR", name == "GIT_WORK_TREE", name == "GIT_CONFIG_PARAMETERS", name == "GIT_CONFIG_COUNT",
			strings.HasPrefix(name, "GIT_CONFIG_KEY_"), strings.HasPrefix(name, "GIT_CONFIG_VALUE_"):
			continue
		}
		out = append(out, kv)
	}
	return out
}
