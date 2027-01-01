package runnercli

import (
	"context"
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
func (c *Config) ownerClaudeDir() (string, error) {
	if c.claudeDir != "" {
		return c.claudeDir, nil
	}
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
func (c *Config) keepSession(configDir, cwd, session string) error {
	owner, err := c.ownerClaudeDir()
	if err != nil {
		return err
	}
	return copySession(configDir, owner, cwd, session)
}

// copySession copies the session file for cwd from the Claude folder srcDir
// into the Claude folder dstDir; see keepSession for how the source is read.
func copySession(srcDir, dstDir, cwd, session string) error {
	return copySessionTo(srcDir, cwd, dstDir, cwd, session, nil)
}

// copySessionTo is copySession for a folder that has another name for the
// agent (srcCwd) than for the owner (dstCwd). check, when set, reads the copy
// before the owner's claude can see it.
func copySessionTo(srcDir, srcCwd, dstDir, dstCwd, session string, check func(path, session string) error) error {
	if !sessionRe.MatchString(session) {
		return fmt.Errorf("session id %q is not a uuid", session)
	}
	root, err := os.OpenRoot(srcDir)
	if err != nil {
		return fmt.Errorf("open the run's claude config: %w", err)
	}
	defer root.Close() //nolint:errcheck // read-only
	rel := filepath.Join("projects", projectDirName(srcCwd), session+".jsonl")
	in, err := root.Open(rel)
	if err != nil {
		return fmt.Errorf("the run's session file: %w", err)
	}
	defer in.Close() //nolint:errcheck // read-only
	if st, serr := in.Stat(); serr != nil || !st.Mode().IsRegular() || st.Size() > maxSessionBytes {
		return errors.New("the run's session file is not a regular file under 64 MB")
	}
	dst := sessionFile(dstDir, dstCwd, session)
	if err = os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return fmt.Errorf("owner's claude projects dir: %w", err)
	}
	// Written under another name first: a crash leaves no half conversation.
	out, err := os.CreateTemp(filepath.Dir(dst), ".iamhero-*.tmp")
	if err != nil {
		return fmt.Errorf("owner's session file: %w", err)
	}
	tmp := out.Name()
	defer os.Remove(tmp) //nolint:errcheck // the finished file has its own name
	_, err = io.Copy(out, io.LimitReader(in, maxSessionBytes))
	if err = errors.Join(err, out.Sync(), out.Close()); err != nil {
		return err
	}
	if check != nil {
		if err = check(tmp, session); err != nil {
			return err
		}
	}
	// Link, not rename: it refuses to replace a file that is there.
	if err = os.Link(tmp, dst); err != nil {
		return fmt.Errorf("owner's session file: %w", err)
	}
	return nil
}

// sessionFile is where the Claude folder dir keeps the session for cwd.
func sessionFile(dir, cwd, session string) string {
	return filepath.Join(dir, "projects", projectDirName(cwd), session+".jsonl")
}

// haveSession: the Claude folder dir has the session for cwd.
func haveSession(dir, cwd, session string) bool {
	if !sessionRe.MatchString(session) {
		return false
	}
	st, err := os.Lstat(sessionFile(dir, cwd, session))
	return err == nil && st.Mode().IsRegular()
}

// sessionInLogin makes sure the session is in the Claude folder login, the
// one the take-over starts on: when it is not (the agent's session was filed
// in the default folder when the run ended), it is copied there from the
// default folder. Claude resumes only sessions of its own folder.
func (c *Config) sessionInLogin(login, cwd, session string) error {
	if haveSession(login, cwd, session) {
		return nil
	}
	owner, err := c.ownerClaudeDir()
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
func (w *Workspace) prepareTakeOver(ctx context.Context, f Folders) error {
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
		if err := disarmNested(ctx, dir); err != nil {
			return err
		}
	}
	return nil
}

// takeOverFolder is where herdr opens a take-over, after the clones are made
// safe: the folder the agent worked in, where its session is filed. That is
// runs/<TASK>, or for a hosted session its copy itself. The session is copied
// into login (the Claude folder the owner chose) when it is not there yet.
func (w *Workspace) takeOverFolder(ctx context.Context, f Folders, session, login string, hosted bool) (string, error) {
	if len(f.Repos) == 0 {
		return "", errors.New("the agent run had no repository: nothing to take over")
	}
	folder := filepath.Dir(f.Main())
	filed := folder
	if hosted {
		folder = sessionFolder(f.Repos)
		filed = realPath(folder) // see keepConversation
	}
	if err := w.Cfg.sessionInLogin(login, filed, session); err != nil {
		return "", err
	}
	return folder, w.prepareTakeOver(ctx, f)
}
