package codelimits

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ErrNoBase: the commit to compare with is not in this clone, or the clone is too short to
// say where HEAD left it.
var ErrNoBase = errors.New("nothing to compare with")

// line is an added or removed line. No is its number in the new file, 0 for a removed one.
type line struct {
	Text string
	No   int
}

// fileDiff is what changed in one file.
type fileDiff struct {
	path           string
	added, removed []line
}

// diff is all that differs from where HEAD left base, committed or not, new files that
// git does not know yet included. A renamed file is a removed and an added one.
type diff struct {
	root, from string
	files      []fileDiff
}

// ownLists: git also leaves alone the ignore and attribute files that the clone's settings
// name, which may be anywhere on the machine.
var ownLists bool

// IgnoreOwnFileLists is for a checker of trees that are not trusted.
func IgnoreOwnFileLists() { ownLists = true }

func settings() []string {
	pairs := [][2]string{{"core.fsmonitor", "false"}, {"core.hooksPath", os.DevNull}}
	if ownLists {
		pairs = append(pairs, [2]string{"core.excludesFile", os.DevNull}, [2]string{"core.attributesFile", os.DevNull})
	}
	out := []string{"GIT_CONFIG_COUNT=" + strconv.Itoa(len(pairs))}
	for i, p := range pairs {
		n := strconv.Itoa(i)
		out = append(out, "GIT_CONFIG_KEY_"+n+"="+p[0], "GIT_CONFIG_VALUE_"+n+"="+p[1])
	}
	return out
}

func git(root string, args ...string) (string, error) { return gitFed(root, "", args...) }

// gitFed is git with input on stdin.
func gitFed(root, input string, args ...string) (string, error) {
	cmd := exec.CommandContext(stopping, "git", args...) //nolint:gosec // git with the arguments of this package
	cmd.Dir, cmd.Stdin = root, strings.NewReader(input)
	// A hook or a rebase names its own repository here, and git would take that one.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return slices.Contains([]string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_PREFIX"}, name)
	})
	// A file monitor or a hook of the settings would be run by a read.
	cmd.Env = append(cmd.Env, settings()...)
	// core.worktree of a repository would have git look at another tree than root.
	// A clone makes a tree of its own and refuses the setting.
	if _, err := lstat(filepath.Join(root, ".git")); err == nil && args[0] != "clone" {
		tree, err := filepath.Abs(root)
		if err != nil {
			return "", err
		}
		cmd.Env = append(cmd.Env, "GIT_WORK_TREE="+tree)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var exit *exec.ExitError
	if err != nil {
		said := strings.TrimSpace(stderr.String() + "\n" + string(out))
		if errors.As(err, &exit) {
			exit.Stderr = append(stderr.Bytes(), out...) // all that it wrote, spaces too
		}
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, said)
	}
	return string(out), nil
}

func readDiff(root, base string) (*diff, error) {
	// The base is resolved once, so a ref that moves cannot change what is compared.
	commit, err := git(root, "rev-parse", "--verify", "--quiet", "--end-of-options", base+"^{commit}")
	if err != nil {
		return nil, noBase(err, base+" is not in this clone")
	}
	from, err := git(root, "merge-base", strings.TrimSpace(commit), "HEAD")
	if err != nil {
		return nil, noBase(err, "HEAD and "+base+" have no commit in common here")
	}
	d := &diff{root: root, from: strings.TrimSpace(from)}
	text, err := git(root, "-c", "core.quotePath=true", "diff", "-U0", "--no-renames", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "--no-color", "--src-prefix=a/", "--dst-prefix=b/", d.from)
	if err != nil {
		return nil, err
	}
	if d.files, err = parseDiff(text); err != nil {
		return nil, err
	}
	fresh, err := git(root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	for rel := range strings.SplitSeq(fresh, "\x00") {
		if rel == "" {
			continue
		}
		if !commented(rel) { // only its name matters
			d.files = append(d.files, fileDiff{path: rel})
			continue
		}
		raw, err := readFile(root, rel)
		if err != nil {
			return nil, err
		}
		f := fileDiff{path: rel}
		for i, l := range strings.Split(string(raw), "\n") {
			f.added = append(f.added, line{l, i + 1})
		}
		d.files = append(d.files, f)
	}
	return d, nil
}

// changed says whether the text of a file is another one, or the file came or went. A file
// of which only the mode changed is in the diff too.
func (d *diff) changed(file string) (bool, error) {
	old, had, err := d.before(file)
	if err != nil {
		return false, err
	}
	now, err := readFile(d.root, file)
	if err != nil && !gone(err) {
		return false, err
	}
	return had != (err == nil) || old != string(now), nil
}

// before returns a file as it was; there is false when it did not exist.
func (d *diff) before(file string) (text string, there bool, err error) {
	name, err := git(d.root, "ls-tree", "--name-only", d.from, "--", file)
	if err != nil || name == "" {
		return "", false, err
	}
	text, err = git(d.root, "show", "--no-ext-diff", "--no-textconv", d.from+":"+file)
	return text, err == nil, err
}

// noBase tells the answer no of git, which is exit code 1 without a word, from a failure.
func noBase(err error, why string) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && len(exit.Stderr) == 0 {
		return fmt.Errorf("%w: %s", ErrNoBase, why)
	}
	return err
}

var hunk = regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// parseDiff reads the output of git diff -U0. It counts the lines of a hunk, so a line of
// a file that looks like a header is none.
func parseDiff(text string) ([]fileDiff, error) {
	var out []fileDiff
	minus, plus, no := 0, 0, 0
	for l := range strings.SplitSeq(text, "\n") {
		switch {
		case minus > 0 && strings.HasPrefix(l, "-"):
			f := &out[len(out)-1]
			f.removed = append(f.removed, line{Text: l[1:]})
			minus--
		case plus > 0 && strings.HasPrefix(l, "+"):
			f := &out[len(out)-1]
			f.added = append(f.added, line{l[1:], no})
			no++
			plus--
		case strings.HasPrefix(l, "diff --git "):
			// The two names are the same without renames, so each is half of the rest.
			names := strings.TrimPrefix(l, "diff --git ")
			name := names[:len(names)/2]
			if strings.HasPrefix(name, `"`) { // git quotes an unusual one as Go does
				var err error
				if name, err = strconv.Unquote(name); err != nil {
					return nil, fmt.Errorf("cannot read the diff at %q: %w", l, err)
				}
			}
			out = append(out, fileDiff{path: strings.TrimPrefix(name, "a/")})
		case strings.HasPrefix(l, "@@ "):
			m := hunk.FindStringSubmatch(l)
			if m == nil || len(out) == 0 {
				return nil, fmt.Errorf("cannot read the diff at %q", l)
			}
			minus, plus = count(m[1]), count(m[3])
			no = count(m[2])
		}
	}
	return out, nil
}

// count is a number of a hunk header, which git leaves out when it is 1.
func count(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 1
	}
	return n
}

// file returns the diff of a path, nil when it did not change.
func (d *diff) file(path string) *fileDiff {
	for i := range d.files {
		if d.files[i].path == path {
			return &d.files[i]
		}
	}
	return nil
}
