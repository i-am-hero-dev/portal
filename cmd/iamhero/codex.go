package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"iamhero.dev/internal/sessionrelay"
)

// codexCmd turns the Codex channel on or off for this machine. On, the
// runner shows every thread open in a Codex TUI on the Sessions page and
// brings the owner's messages into them; the turn's final answer comes
// back as the reply. It is a file, so the running runner picks the change
// up on its next poll without a restart.
//
// `on <dir>...` also limits the channel to those folders (subfolders
// included): threads elsewhere are not announced and never written to.
// `on` alone keeps the folders already chosen; `all` lifts the limit.
func codexCmd(args []string, w io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	arg, dirs := args[0], args[1:]
	if len(dirs) > 0 && arg != "on" {
		return errUsage
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("home dir: %w", err)
	}
	flag := sessionrelay.CodexFlagPath(home)
	folders := sessionrelay.CodexFoldersPath(home)
	switch arg {
	case "on":
		if len(dirs) > 0 {
			abs := make([]string, 0, len(dirs))
			for _, d := range dirs {
				a, aerr := filepath.Abs(d)
				if aerr != nil {
					return fmt.Errorf("folder %s: %w", d, aerr)
				}
				abs = append(abs, a)
			}
			if err = sessionrelay.SetCodexFolders(folders, abs); err != nil {
				return fmt.Errorf("save folders: %w", err)
			}
		}
		if err = os.MkdirAll(filepath.Dir(flag), 0o700); err != nil {
			return fmt.Errorf("config dir: %w", err)
		}
		if err = os.WriteFile(flag, []byte("on\n"), 0o600); err != nil {
			return fmt.Errorf("turn on: %w", err)
		}
		_, err = fmt.Fprintln(w, "codex channel on: open Codex threads appear on the Sessions page within a minute (needs `iamhero serve` running and Codex's app-server daemon)")
		return err
	case "all":
		if err = sessionrelay.SetCodexFolders(folders, nil); err != nil {
			return fmt.Errorf("lift folder limit: %w", err)
		}
		_, err = fmt.Fprintln(w, "codex channel: every open thread is served (no folder limit)")
		return err
	case "off":
		if err = os.Remove(flag); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("turn off: %w", err)
		}
		_, err = fmt.Fprintln(w, "codex channel off")
		return err
	case "status":
		state := "off"
		if _, err = os.Stat(flag); err == nil {
			state = "on"
		}
		if _, err = fmt.Fprintln(w, "codex channel", state); err != nil {
			return err
		}
		if limit := sessionrelay.LoadPiAllow(folders); len(limit) > 0 {
			_, err = fmt.Fprintln(w, "folders:", strings.Join(limit, ", "))
		} else {
			_, err = fmt.Fprintln(w, "folders: all")
		}
		return err
	}
	return errUsage
}
