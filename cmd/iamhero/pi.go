package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"iamhero.dev/internal/sessionrelay"
	"iamhero.dev/internal/sessionrelay/piext"
)

// piCmd installs or removes the iamhero extension for Pi and manages the
// folder allowlist. Installed, every Pi session started afterwards listens
// for the runner, but the runner serves only sessions whose folder is on
// the allowlist (`iamhero pi allow`). Pi sessions already open load the
// extension after /reload.
func piCmd(args []string, w io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("home dir: %w", err)
	}
	ext := filepath.Join(home, ".pi", "agent", "extensions", "iamhero.ts")
	force := len(args) > 1 && args[1] == "--force"
	switch args[0] {
	case "install":
		if len(args) == 2 && !force {
			return errUsage
		}
		if err := piInstall(w, ext, force); err != nil {
			return err
		}
		return piMCPInstall(w, home)
	case "uninstall":
		if len(args) == 2 && !force {
			return errUsage
		}
		if err := piUninstall(w, ext, force); err != nil {
			return err
		}
		return piMCPUninstall(home)
	case "status":
		if len(args) != 1 {
			return errUsage
		}
		return piStatus(w, home, ext)
	case "allow", "disallow":
		return piAllow(w, home, args)
	}
	return errUsage
}

// piGuard refuses to touch a file at the extension path that is not an
// untouched file of ours, unless force is set. Not ours or edited by hand:
// overwriting or deleting would destroy someone's work.
func piGuard(ext string, force bool) (piext.State, error) {
	b, err := os.ReadFile(ext) //nolint:gosec // fixed path under home
	if errors.Is(err, os.ErrNotExist) {
		return piext.Missing, nil
	}
	if err != nil {
		return piext.Missing, fmt.Errorf("read %s: %w", ext, err)
	}
	st, _ := piext.Inspect(b)
	switch {
	case st == piext.Foreign && !force:
		return st, fmt.Errorf("%s is not an iamhero extension; leaving it alone (--force to replace it)", ext)
	case st == piext.Modified && !force:
		return st, fmt.Errorf("%s was changed after install; leaving it alone (--force to discard the changes)", ext)
	}
	return st, nil
}

func piInstall(w io.Writer, ext string, force bool) error {
	if _, err := piGuard(ext, force); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(ext), 0o755); err != nil { //nolint:gosec // Pi's own extensions folder
		return fmt.Errorf("extensions folder: %w", err)
	}
	if err := os.WriteFile(ext, piext.Rendered(), 0o644); err != nil { //nolint:gosec // Pi reads it; no secret in it
		return fmt.Errorf("write %s: %w", ext, err)
	}
	_, err := fmt.Fprintf(w, "installed %s (version %d)\nnew Pi sessions connect to the runner; in an open one run /reload\nthe runner serves only allowed folders: iamhero pi allow [dir]\n", ext, piext.Version())
	return err
}

func piUninstall(w io.Writer, ext string, force bool) error {
	st, err := piGuard(ext, force)
	if err != nil {
		return err
	}
	if st == piext.Missing {
		_, err = fmt.Fprintln(w, "not installed")
		return err
	}
	if err = os.Remove(ext); err != nil {
		return fmt.Errorf("remove %s: %w", ext, err)
	}
	_, err = fmt.Fprintln(w, "removed; Pi sessions stop listening after /reload or a restart")
	return err
}

// piAllow adds or removes a folder (default: the current one) on the
// allowlist the runner reads every scan.
func piAllow(w io.Writer, home string, args []string) error {
	dir := ""
	if len(args) == 2 {
		dir = args[1]
	}
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("current folder: %w", err)
		}
		dir = wd
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("folder: %w", err)
	}
	path := sessionrelay.PiAllowFile(home)
	if args[0] == "allow" {
		err = sessionrelay.AddPiAllow(path, abs)
	} else {
		err = sessionrelay.RemovePiAllow(path, abs)
	}
	if err != nil {
		return fmt.Errorf("allowlist %s: %w", path, err)
	}
	_, err = fmt.Fprintf(w, "%s: %s (and everything under it)\n", args[0], abs)
	return err
}

// piStatus says whether the extension is installed and current, which
// folders are allowed, and which Pi sessions are listening now.
func piStatus(w io.Writer, home, ext string) error {
	line, _ := piExtState(ext)
	if _, err := fmt.Fprintln(w, "pi extension:", line); err != nil {
		return err
	}
	allow := sessionrelay.LoadPiAllow(sessionrelay.PiAllowFile(home))
	if _, err := fmt.Fprintf(w, "allowed folders: %d\n", len(allow)); err != nil {
		return err
	}
	for _, a := range allow {
		if _, err := fmt.Fprintln(w, "  ", a); err != nil {
			return err
		}
	}
	live := sessionrelay.DiscoverPi(sessionrelay.PiDir(home), sessionrelay.ProcessAlive)
	_, err := fmt.Fprintf(w, "pi sessions listening: %d\n", len(live))
	for _, s := range live {
		if err != nil {
			break
		}
		note := "not allowed"
		if sessionrelay.PiAllowed(allow, s.Cwd) {
			note = "served"
		}
		pong, perr := sessionrelay.PiPing(s.Sock)
		ans := fmt.Sprintf("socket answers, extension v%d", pong.ExtVersion)
		if perr != nil {
			ans = "socket does not answer"
		}
		_, err = fmt.Fprintf(w, "  %s  %s  [%s; %s]\n", s.SessionID, s.Cwd, note, ans)
	}
	return err
}

// piExtState describes the installed file in words and reports whether it
// needs attention (anything but installed-and-current or not installed).
func piExtState(ext string) (string, bool) {
	b, err := os.ReadFile(ext) //nolint:gosec // fixed path under home
	if err != nil {
		return "not installed (iamhero pi install)", false
	}
	st, v := piext.Inspect(b)
	switch st {
	case piext.Current:
		return fmt.Sprintf("installed, version %d", v), false
	case piext.Older:
		return fmt.Sprintf("installed, older version %d (this binary has %d; iamhero pi install updates it)", v, piext.Version()), true
	case piext.Modified:
		return "installed but edited by hand (iamhero pi install --force restores it)", true
	}
	return ext + " is not an iamhero extension (iamhero pi install --force replaces it)", true
}
