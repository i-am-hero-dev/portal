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

	"iamhero.dev/pkg/reponame"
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

// validRepoName reports whether s is owner/name safe in a path and a URL;
// "." and ".." (which climb out of a folder) are refused by the shared check.
func validRepoName(s string) bool { return reponame.Valid(s) }

// gitTimeout bounds one git call (worktree add on a large repo included).
const gitTimeout = 2 * time.Minute

// gitTimeKey is the context key of another limit than gitTimeout, see fillReview.
type gitTimeKey struct{}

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
	caller, limitOf := ctx, gitTimeout
	if d, ok := ctx.Value(gitTimeKey{}).(time.Duration); ok {
		limitOf = d
	}
	ctx, cancel := context.WithTimeout(ctx, limitOf)
	defer cancel()
	full := append(append([]string{}, safeFlags...), args...)
	cmd := exec.CommandContext(ctx, "git", full...) //nolint:gosec // fixed binary, checked arguments
	cmd.Dir = dir
	cmd.WaitDelay = 10 * time.Second // a child of a killed git can keep its output open
	cmd.Env = append(cleanGitEnv(os.Environ()),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0",
		"GIT_NO_REPLACE_OBJECTS=1", "GIT_GRAFT_FILE="+os.DevNull, // a commit is what its hash says
	)
	cmd.Env = append(cmd.Env, env...)
	stdout := &limitWriter{limit: limit}
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = stdout, &stderr
	if err := cmd.Run(); err != nil {
		if stdout.exceeded {
			return nil, fmt.Errorf("git %s: %w (over %d bytes)", strings.Join(args, " "), errOutputTooLarge, limit)
		}
		if caller.Err() == nil && ctx.Err() != nil { // else it reads only "signal: killed"
			return nil, fmt.Errorf("git %s stopped after %s: %w: %s (git %s, in %s)", gitVerb(args), limitOf, err, gitSaid(stderr.String()), strings.Join(args, " "), dir)
		}
		return nil, fmt.Errorf("git %s: %w: %s (git %s, in %s)", gitVerb(args), err, gitSaid(stderr.String()), strings.Join(args, " "), dir)
	}
	return stdout.buf.Bytes(), nil
}

// gitVerb is the command in the arguments of git, behind its options.
func gitVerb(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" || args[i] == "-C" {
			i++
		} else if !strings.HasPrefix(args[i], "-") {
			return args[i]
		}
	}
	return strings.Join(args, " ")
}

// longPath is an absolute path of more than two parts, up to its last one.
var longPath = regexp.MustCompile(`(^|[\s'"(:=])/(?:[^\s'"/]+/){2,}`)

// quotedPath is an absolute path in quotes. It can have spaces, and quotes of its own: it
// ends at one that no name goes on after.
var quotedPath = regexp.MustCompile(`(?m)'/.*?'(?:[\s.,:;)]|$)|"/.*?"(?:[\s.,:;)]|$)`)

// shortQuoted cuts what quotedPath found like longPath, to its last part.
func shortQuoted(found string) string {
	end := strings.LastIndexByte(found, found[0])
	path := strings.TrimRight(found[1:end], "/")
	last := strings.LastIndexByte(path, '/')
	if last < 0 || strings.Count(path[:last], "/") < 2 {
		return found
	}
	return found[:1] + "..." + path[last:] + found[end:]
}

// failureLine is the start of a line in which git names a failure.
var failureLine = regexp.MustCompile(`(?m)^(?:fatal|error): `)

// gitSaid is what git wrote about a failure, from its first line that names one, and long
// paths cut to their last part: whoever reads a reason sees only its beginning. The command
// and its folder, which follow, have the whole paths.
func gitSaid(stderr string) string {
	said := strings.TrimSpace(stderr)
	if at := failureLine.FindStringIndex(said); at != nil && at[0] > 0 {
		said = said[at[0]:] + "\n" + strings.TrimSpace(said[:at[0]])
	}
	said = quotedPath.ReplaceAllStringFunc(said, shortQuoted)
	return longPath.ReplaceAllString(said, "$1.../")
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
