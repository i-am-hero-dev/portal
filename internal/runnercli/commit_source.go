package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"iamhero.dev/internal/runner/proto"
)

// commitSource is a clone at the reviewed commit and what the reviewer reads.
type commitSource struct {
	Dir   string // the clone
	Notes string // next to the clone: diff.patch, task.md, rules/, findings.json
	What  string // which change the diff shows
	Rules []string
}

// defaultRef names the reviewed repo's default branch inside the clone.
const defaultRef = "refs/remotes/checkout/default"

// prepareCommit clones the run's repo into a folder of its own and checks out
// the commit. A commit that is only on a pull request's branch is fetched too.
func (w *Workspace) prepareCommit(ctx context.Context, r *proto.Run) (*commitSource, error) {
	j := r.Review
	root := filepath.Join(w.Cfg.DataDir, reviewsDir, r.ID)
	if err := os.RemoveAll(root); err != nil {
		return nil, fmt.Errorf("clear the review folder: %w", err)
	}
	_, name, _ := strings.Cut(j.Repo, "/")
	src := &commitSource{Dir: filepath.Join(root, name), Notes: filepath.Join(root, reviewDirName)}
	if err := os.MkdirAll(filepath.Join(src.Notes, "rules"), 0o700); err != nil {
		return nil, fmt.Errorf("review folder: %w", err)
	}
	if err := w.cloneAt(ctx, r.ID, j.Repo, j.SHA, src.Dir); err != nil {
		return nil, err
	}
	return src, src.write(ctx, r)
}

// cloneAt makes dir a clone of the repo at the commit, with the default branch as
// defaultRef. Nothing else of the source is in it. id names who asks the hub for a token.
func (w *Workspace) cloneAt(ctx context.Context, id, repo, sha, dir string) error {
	from, err := w.source(ctx, id, repo)
	if err != nil {
		return err
	}
	base, err := freshDefault(ctx, from)
	if err != nil {
		return err
	}
	ref, err := Git(ctx, from, "rev-parse", "--symbolic-full-name", base)
	if err != nil || ref == "" {
		return fmt.Errorf("default branch %s of %s: %w", base, repo, err)
	}
	if err = w.haveCommit(ctx, id, repo, sha, from); err != nil {
		return err
	}
	if err = os.Mkdir(dir, 0o700); err != nil {
		return fmt.Errorf("folder of the clone: %w", err)
	}
	if _, err = Git(ctx, dir, "init", "--quiet"); err != nil {
		return err
	}
	env := gitConfigEnv("protocol.file.allow", "always", "fetch.fsckObjects", "true")
	if _, err = GitEnv(ctx, dir, env, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", from, "+"+ref+":"+defaultRef, "+"+sha+":refs/remotes/checkout/reviewed"); err != nil {
		return fmt.Errorf("copy %s: %w", sha[:8], err)
	}
	_, err = Git(ctx, dir, "checkout", "--quiet", "--detach", sha)
	return err
}

// haveCommit makes sure the source holds the commit, asking GitHub for it by
// its hash when no fetched branch had it.
func (w *Workspace) haveCommit(ctx context.Context, runID, repo, sha, from string) error {
	_, here := Git(ctx, from, "cat-file", "-e", sha+"^{commit}")
	if here == nil {
		return nil
	}
	auth, tokErr := gitAuth{}, error(nil)
	if bare, _ := Git(ctx, from, "rev-parse", "--is-bare-repository"); bare == "true" { //nolint:errcheck // not a mirror: the owner's own credentials
		auth, tokErr = w.fetchEnv(ctx, runID, repo)
		defer lockMirror(from)()
	}
	_, err := GitEnv(ctx, from, auth.env, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "origin", sha)
	if err == nil {
		return nil
	}
	said := auth.scrub(err.Error())
	if gitAnswered(here) && gitAnswered(err) && strings.Contains(said, "not our ref "+sha) {
		return noCommit{fmt.Errorf("commit %s is not in %s: %s", sha[:8], repo, said)}
	}
	if !gitAnswered(here) {
		said = here.Error() + "\n" + said
	}
	if tokErr != nil { // before the words of git, which are long
		return fmt.Errorf("look for commit %s in %s: %w: %s", sha[:8], repo, tokErr, said)
	}
	return fmt.Errorf("look for commit %s in %s: %s", sha[:8], repo, said)
}

// noCommit is the answer of a repo that it lacks a commit. Any other failure of a lookup
// says nothing about the commit.
type noCommit struct{ error }

// gitAnswered says whether the failed git ended by itself, and was not stopped.
func gitAnswered(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() > 0
}

// write puts the diff, the task and the rules next to the clone.
func (s *commitSource) write(ctx context.Context, r *proto.Run) error {
	cmds, err := s.change(ctx, r.Review)
	if err != nil {
		return err
	}
	var b strings.Builder
	files := map[string]bool{}
	for _, c := range cmds {
		names, nerr := gitBytes(ctx, s.Dir, maxReviewDiff, append(c.names, "--")...)
		if nerr != nil {
			return fmt.Errorf("list the changed files: %w", nerr)
		}
		for n := range strings.SplitSeq(string(names), "\x00") {
			if n = strings.TrimSpace(n); n != "" {
				files[n] = true
			}
		}
		fmt.Fprintf(&b, "### git %s\n", strings.Join(c.diff, " "))
		out, derr := gitBytes(ctx, s.Dir, maxReviewDiff, append(c.diff, "--")...)
		if errors.Is(derr, errOutputTooLarge) || b.Len()+len(out) > maxReviewDiff {
			b.WriteString("Too long to show here: run this command in the repository.\n\n")
			continue
		}
		if derr != nil {
			return fmt.Errorf("read the change: %w", derr)
		}
		b.WriteString(string(out) + "\n")
	}
	if err = s.rules(ctx, files); err != nil {
		return err
	}
	for name, text := range map[string]string{"diff.patch": b.String(), "task.md": r.TaskData} {
		if err = os.WriteFile(filepath.Join(s.Notes, name), []byte(text), 0o600); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}
	return nil
}

// gitChange is a change as two git commands: its diff and its file names.
type gitChange struct{ diff, names []string }

// change is what the hand-over changed: the reported commits one by one once
// they are on the default branch, where other people's work lies between them;
// else everything the branch adds to it.
func (s *commitSource) change(ctx context.Context, j *proto.ReviewJob) ([]gitChange, error) {
	quiet := []string{"--no-ext-diff", "--no-textconv"}
	names := []string{"--name-only", "--no-renames", "-z"}
	if !isAncestor(ctx, s.Dir, j.SHA, defaultRef) {
		from, err := Git(ctx, s.Dir, "merge-base", defaultRef, j.SHA)
		if err != nil {
			return nil, fmt.Errorf("%s has no common history with the default branch: %w", j.SHA[:8], err)
		}
		s.What = "everything " + j.SHA[:8] + " adds to the default branch"
		diff := append([]string{"diff"}, quiet...)
		return []gitChange{{diff: append(diff, from, j.SHA), names: append(append([]string{"diff"}, names...), from, j.SHA)}}, nil
	}
	var out []gitChange
	var shown []string
	for _, c := range append(append([]string{}, j.Commits...), j.SHA) {
		if len(shown) > 0 && (c == j.SHA && shown[len(shown)-1] == j.SHA[:8]) || !isAncestor(ctx, s.Dir, c, j.SHA) {
			continue // named twice, or a commit of another repo or branch
		}
		shown = append(shown, c[:8])
		diff := append([]string{"show", "--first-parent", "-m"}, quiet...)
		out = append(out, gitChange{
			diff: append(diff, c), names: append(append([]string{"show", "--first-parent", "-m", "--format="}, names...), c),
		})
	}
	s.What = "commits " + strings.Join(shown, ", ")
	return out, nil
}

// maxRules and maxRuleSize bound the rule files handed to the reviewer.
const (
	maxRules    = 20
	maxRuleSize = 128 << 10
)

// rules copies the CLAUDE.md and AGENTS.md that apply to the changed files, as
// the default branch has them: a change must not loosen the rules it is judged by.
func (s *commitSource) rules(ctx context.Context, files map[string]bool) error {
	dirs := map[string]bool{".": true}
	for f := range files {
		for d := path.Dir(f); d != "." && d != "/"; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	list, err := gitBytes(ctx, s.Dir, 16<<20, "ls-tree", "-r", "-z", "--name-only", defaultRef)
	if err != nil {
		return fmt.Errorf("list the rule files: %w", err)
	}
	for f := range strings.SplitSeq(string(list), "\x00") {
		if b := path.Base(f); (b != "CLAUDE.md" && b != "AGENTS.md") || !dirs[path.Dir(f)] || len(s.Rules) == maxRules {
			continue
		}
		text, rerr := gitBytes(ctx, s.Dir, maxRuleSize, "cat-file", "blob", defaultRef+":"+f)
		if rerr != nil {
			continue // a link to another rule file, or too long to read
		}
		at := filepath.Join(s.Notes, "rules", fmt.Sprintf("%02d-%s", len(s.Rules)+1, strings.ReplaceAll(f, "/", "__")))
		if err = os.WriteFile(at, text, 0o600); err != nil {
			return fmt.Errorf("write a rule file: %w", err)
		}
		s.Rules = append(s.Rules, f)
	}
	return nil
}
