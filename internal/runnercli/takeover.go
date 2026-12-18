package runnercli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

// sessionRe is a Claude session id: the runner makes them (newUUID) and
// only such ids reach file names and claude's argv (HERO-206 review).
var sessionRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// maxSessionBytes caps the copied session file (a planted /dev/zero or a
// huge file must not fill the disk).
const maxSessionBytes = 64 << 20

// nonAlnum is what claude replaces by "-" when it names a project folder
// after the working directory.
var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// projectDirName is claude's folder name for sessions started in cwd.
func projectDirName(cwd string) string { return nonAlnum.ReplaceAllString(cwd, "-") }

// ownerClaudeDir is the owner's own Claude folder (CLAUDE_CONFIG_DIR of
// the runner, else ~/.claude): where an interactive claude looks for
// sessions to resume.
func ownerClaudeDir() (string, error) {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("home dir: %w", err)
	}
	return filepath.Join(home, ".claude"), nil
}

// keepSession copies an auto run's session file into the owner's Claude
// folder (HERO-206), so "Take over" can resume it after the run's config
// is deleted. The run's config folder was writable from the VM, so it is
// read through an os.Root at the exact path claude uses for cwd (no glob),
// only a regular file, at most maxSessionBytes, and an existing file in
// the owner's folder is never overwritten.
func keepSession(configDir, cwd, session string) error {
	owner, err := ownerClaudeDir()
	if err != nil {
		return err
	}
	return copySession(configDir, owner, cwd, session)
}

// copySession copies the session file for cwd from the Claude folder srcDir
// into the Claude folder dstDir; see keepSession for how the source is read.
func copySession(srcDir, dstDir, cwd, session string) error {
	if !sessionRe.MatchString(session) {
		return fmt.Errorf("session id %q is not a uuid", session)
	}
	root, err := os.OpenRoot(srcDir)
	if err != nil {
		return fmt.Errorf("open the run's claude config: %w", err)
	}
	defer root.Close() //nolint:errcheck // read-only
	rel := filepath.Join("projects", projectDirName(cwd), session+".jsonl")
	in, err := root.Open(rel)
	if err != nil {
		return fmt.Errorf("the run's session file: %w", err)
	}
	defer in.Close() //nolint:errcheck // read-only
	if st, serr := in.Stat(); serr != nil || !st.Mode().IsRegular() || st.Size() > maxSessionBytes {
		return errors.New("the run's session file is not a regular file under 64 MB")
	}
	dst := filepath.Join(dstDir, "projects", projectDirName(cwd), session+".jsonl")
	if err = os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return fmt.Errorf("owner's claude projects dir: %w", err)
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // our own name: uuid in claude's folder
	if err != nil {
		return fmt.Errorf("owner's session file: %w", err)
	}
	if _, err = io.Copy(out, io.LimitReader(in, maxSessionBytes)); err != nil {
		_ = out.Close()    //nolint:errcheck // the copy error wins
		_ = os.Remove(dst) //nolint:errcheck // best effort: no half file
		return err
	}
	return out.Close()
}

// haveSession: the Claude folder dir has the session for cwd.
func haveSession(dir, cwd, session string) bool {
	if !sessionRe.MatchString(session) {
		return false
	}
	st, err := os.Lstat(filepath.Join(dir, "projects", projectDirName(cwd), session+".jsonl"))
	return err == nil && st.Mode().IsRegular()
}

// sessionInLogin makes sure the session is in the Claude folder login, the
// one the take-over starts on: when it is not (the agent's session was filed
// in the default folder when the run ended), it is copied there from the
// default folder. Claude resumes only sessions of its own folder.
func sessionInLogin(login, cwd, session string) error {
	if haveSession(login, cwd, session) {
		return nil
	}
	owner, err := ownerClaudeDir()
	if err != nil {
		return err
	}
	if filepath.Clean(owner) == filepath.Clean(login) || !haveSession(owner, cwd, session) {
		return fmt.Errorf("the agent's session %s is not on this machine", session)
	}
	return copySession(owner, login, cwd, session)
}

// prepareTakeOver makes the agent's clones safe for the owner's claude on
// the host (HERO-206 review): the .git rules of makeCloneSafe, and no git
// hooks left in .git/hooks. Project settings in the folder are not trusted
// either: the take-over claude starts with --setting-sources user.
func (w *Workspace) prepareTakeOver(f Folders) error {
	for _, dir := range f.Repos {
		fo, err := w.Reg.Find(dir)
		if err != nil || fo.Kind != KindClone {
			return fmt.Errorf("%s is not an agent run's clone", dir)
		}
		if err := makeCloneSafe(dir, fo.Checkout); err != nil {
			return err
		}
		if err := os.RemoveAll(filepath.Join(dir, ".git", "hooks")); err != nil {
			return fmt.Errorf("remove the clone's hooks: %w", err)
		}
	}
	return nil
}

// takeOverFolder is where herdr opens a take-over: runs/<TASK>, where the
// agent worked and its session is filed, after the clones are made safe. The
// session is copied into login (the Claude folder the owner chose) when it is
// not there yet.
func (w *Workspace) takeOverFolder(f Folders, session, login string) (string, error) {
	if len(f.Repos) == 0 {
		return "", errors.New("the agent run had no repository: nothing to take over")
	}
	folder := filepath.Dir(f.Main())
	if err := sessionInLogin(login, folder, session); err != nil {
		return "", err
	}
	return folder, w.prepareTakeOver(f)
}
