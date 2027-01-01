// Command check runs the checks of internal/codelimits over the repository it is started
// in: go run ./internal/codelimits/check [base]. What changed is compared with base,
// origin/main when none is given. It prints a line starting with "rule: " for each finding
// and exits 1; 2 means that it could not check, and then it prints none. go run answers 1
// to both: only the lines tell them apart there.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"iamhero.dev/internal/codelimits"
)

// built is set by make rules-checker. That binary checks trees that are not trusted, so
// it runs no code of them: the written tool list is left to go run and CI.
var built string

func main() {
	base := "origin/main"
	if len(os.Args) > 1 {
		base = os.Args[1]
	}
	// A stop ends the work and not the process: the one who writes the copy removes it, after
	// the writing ended. The signals stay caught to the end, so lines once begun are all printed.
	ctx, release := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	_ = release
	codelimits.StopOn(ctx)
	checks := []func(root, base string) ([]string, error){codelimits.Changes}
	if built == "" {
		checks = append(checks, codelimits.StaleToolList)
	} else if err := isolate(); err != nil {
		fail(err)
	}
	found, err := codelimits.Lines(".")
	if err == nil {
		var tests []string
		tests, err = codelimits.Tests(".")
		found = append(found, tests...)
	}
	for _, check := range checks {
		if err != nil {
			break
		}
		var more []string
		more, err = check(".", base)
		found = append(found, more...)
	}
	if errors.Is(err, codelimits.ErrNoBase) && len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, "check: %v. NOT checked: comment length and task keys in comments, that the lists of old files only shrink, the list of the MCP tools and the skill beside it. Fetch origin/main for them\n", err)
		err = nil
	}
	if err != nil {
		fail(err)
	}
	drop()
	// The last look: a stop before the first rule line is 2.
	if ctx.Err() != nil {
		fail(errors.New("stopped by a signal"))
	}
	for _, f := range found {
		fmt.Println("rule: " + codelimits.OneLine(f))
	}
	if len(found) > 0 {
		os.Exit(1)
	}
}

// isolate keeps the user's git settings away and moves to a copy of the tree in a repository
// of its own.
func isolate() error {
	for _, name := range []string{"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM"} {
		if err := os.Setenv(name, os.DevNull); err != nil {
			return err
		}
	}
	codelimits.IgnoreOwnFileLists()
	dir, err := os.MkdirTemp("", "rules-tree-")
	if err != nil {
		return err
	}
	drop = func() { _ = os.RemoveAll(dir) } //nolint:errcheck // a temporary copy
	if err := codelimits.FreezeInto(".", dir); err != nil {
		return err
	}
	return os.Chdir(dir)
}

// drop removes the copy of the tree that the built binary checks.
var drop = func() {}

func fail(err error) {
	drop()
	fmt.Fprintln(os.Stderr, "check:", err)
	os.Exit(2)
}
