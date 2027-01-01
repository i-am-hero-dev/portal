package codelimits

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// ownRepository makes dir a repository with the commits, HEAD, index and refs of the clone
// at root and with none of its settings. It reads them as files and runs no git there.
func ownRepository(root, dir string) error {
	gitDir, err := gitDirOf(root)
	if err != nil {
		return err
	}
	defer func() { _ = gitDir.Close() }() //nolint:errcheck // only read
	if found, err := has(gitDir, "reftable"); found || err != nil {
		return errors.Join(errors.New("the clone stores its refs as reftable, which the checker does not read"), err)
	}
	format, err := objectFormat(gitDir, dir)
	if err != nil {
		return err
	}
	if _, err := git(dir, "init", "-q", "--template=", "--object-format="+format); err != nil {
		return err
	}
	// A replaced object or a remembered listing of the clone's must not hide a change.
	for _, off := range []string{"core.useReplaceRefs", "core.untrackedCache"} {
		if _, err := git(dir, "config", off, "false"); err != nil {
			return err
		}
	}
	return copyClone(gitDir, filepath.Join(dir, ".git"))
}

// copyClone copies in the order that keeps the copy whole while git works in the clone:
// what names an object before the objects, and packs after the loose objects.
func copyClone(gitDir *os.File, own string) error {
	budget := int64(maxCopy)
	refs := &copier{own: own, left: &budget, take: noLinks}
	if err := refs.refs(gitDir); err != nil {
		return err
	}
	if err := refs.ref(gitDir, "packed-refs"); err != nil {
		return err
	}
	for _, name := range []string{"shallow", "info/exclude"} {
		if err := refs.state(gitDir, name); err != nil {
			return err
		}
	}
	// The index before the shared one that it names: git writes them the other way round.
	if err := refs.ref(gitDir, "HEAD"); err != nil {
		return err
	}
	if err := refs.state(gitDir, "index"); err != nil {
		return err
	}
	shared, err := sharedIndexes(gitDir)
	if err != nil {
		return err
	}
	for _, name := range shared {
		if err := refs.state(gitDir, name); err != nil {
			return err
		}
	}
	if err := refs.headRef(gitDir); err != nil {
		return err
	}
	return copyObjects(gitDir, own, &budget)
}

// headRef copies the branch of HEAD again: it may be newer than the refs that were copied.
// HEAD is not trusted, and a name with ".." would write another file of the copy, such as config.
func (c *copier) headRef(gitDir *os.File) error {
	head, err := readFile(c.own, "HEAD")
	if err != nil {
		return err
	}
	// Only the end of the line goes: a name is bytes, and no space or encoding of it is ours.
	name, ok := strings.CutPrefix(strings.TrimSuffix(string(head), "\n"), "ref: ")
	if !ok || !refName(name) {
		return nil
	}
	return c.ref(gitDir, name)
}

// refs copies the folder of the refs; one that the clone does not have is left out.
func (c *copier) refs(gitDir *os.File) error {
	dir, err := openUnlinked(gitDir, "refs")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return c.open(dir, "refs")
}

// refName: a branch below refs/ with no part that names the folder or the one above it.
func refName(name string) bool {
	return strings.HasPrefix(name, "refs/") && !slices.ContainsFunc(strings.Split(name, "/"), func(part string) bool {
		return part == "" || part == "." || part == ".."
	})
}

// maxState bounds a file of the git folder; an index of this repo has a fraction of a percent.
const maxState = 1 << 28

// state copies a file of a git folder; one that the clone does not have is left out. A
// link that leaves the folder is refused: git names the lines that it cannot read.
func (c *copier) state(folder *os.File, name string) error {
	file, err := openBelow(folder, name)
	return c.keep(file, err, name)
}

// ref is state of a file that holds refs.
func (c *copier) ref(folder *os.File, name string) error {
	file, err := openUnlinked(folder, name)
	return c.keep(file, err, name)
}

// keep writes the opened state file into the copy.
func (c *copier) keep(file *os.File, err error, name string) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	text, err := readState(file)
	if err != nil {
		return err
	}
	if *c.left -= int64(len(text)); *c.left < 0 {
		return errTooMuch
	}
	to := filepath.Join(c.own, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	// Not through a link: nothing puts one here, and a write must not depend on that.
	out, err := openFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, err = out.Write(text)
	return errors.Join(err, out.Close())
}

// readState reads and closes a plain file; a pipe or a device would never end.
func readState(file *os.File) ([]byte, error) {
	defer func() { _ = file.Close() }() //nolint:errcheck // only read
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxState {
		return nil, fmt.Errorf("%s is no plain file of a usual size", file.Name())
	}
	return io.ReadAll(io.LimitReader(file, maxState))
}

// there says whether the copy has the name; no link that leaves it is looked through.
func there(dir, name string) (bool, error) {
	parent, err := openIn(dir, path.Dir(name))
	if err != nil {
		if gone(err) {
			return false, nil
		}
		return false, err
	}
	defer func() { _ = parent.Close() }() //nolint:errcheck // only read
	return has(parent, path.Base(name))
}

// has says whether the open folder has the name, a link included.
func has(dir *os.File, name string) (bool, error) {
	var st unix.Stat_t
	err := statName(int(dir.Fd()), filepath.Join(dir.Name(), name), name, &st)
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) {
		return false, nil
	}
	return err == nil, err
}

// unflag clears what tells git not to look at a file that is in the copy.
func unflag(dir string) error {
	out, err := git(dir, "ls-files", "-v", "-z")
	if err != nil {
		return err
	}
	var assumed, skipped []string
	for entry := range strings.SplitSeq(out, "\x00") {
		tag, name, ok := strings.Cut(entry, " ")
		if !ok {
			continue
		}
		if tag == strings.ToLower(tag) {
			assumed = append(assumed, name)
		}
		// A file that is not there was left out of a sparse checkout.
		if strings.EqualFold(tag, "S") {
			found, err := there(dir, name)
			if err != nil {
				return err
			}
			if found {
				skipped = append(skipped, name)
			}
		}
	}
	for flag, names := range map[string][]string{"--no-assume-unchanged": assumed, "--no-skip-worktree": skipped} {
		for some := range slices.Chunk(names, 200) {
			if _, err := git(dir, append([]string{"update-index", flag, "--"}, some...)...); err != nil {
				return err
			}
		}
	}
	return nil
}
