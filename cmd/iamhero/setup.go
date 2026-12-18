package main

import (
	"fmt"
	"io"

	"iamhero.dev/internal/clisetup"
)

// setupAllowlistCmd adds the iamhero channel to Claude Code's managed
// settings (needs root: the setup skill runs it with sudo).
func setupAllowlistCmd(w io.Writer) error {
	path, err := clisetup.ManagedSettingsPath()
	if err != nil {
		return err
	}
	changed, err := clisetup.WriteAllowlist(path)
	if err != nil {
		return err
	}
	if !changed {
		fmt.Fprintln(w, "already allowed:", path)
		return nil
	}
	fmt.Fprintln(w, "updated", path)
	return nil
}

// setupAllowlistCheck exits 0 when the iamhero plugin is already allowed,
// 1 when the allowlist still has to be written (or cannot be read).
func setupAllowlistCheck(w io.Writer) int {
	path, err := clisetup.ManagedSettingsPath()
	if err != nil {
		fmt.Fprintln(w, err)
		return 1
	}
	ok, err := clisetup.Allowed(path)
	switch {
	case err != nil:
		fmt.Fprintln(w, err)
		return 1
	case !ok:
		fmt.Fprintln(w, "not allowed yet:", path)
		return 1
	}
	fmt.Fprintln(w, "allowed:", path)
	return 0
}
