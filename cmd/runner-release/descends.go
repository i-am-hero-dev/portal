package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// commitID is a commit id as runner-release gets it; anything else never reaches git.
var commitID = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// gitDescends asks the git checkout in dir ("" = the working directory) whether older is
// an ancestor of newer. Any doubt (a clone without the commit, an id that names several
// objects, git failing) is false, so the build that another writer published stays; a
// failure other than "not an ancestor" is said on stderr.
func gitDescends(ctx context.Context, dir string) func(newer, older string) bool {
	return func(newer, older string) bool {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		n, err := fullCommit(ctx, dir, newer)
		if err == nil {
			older, err = fullCommit(ctx, dir, older)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "runner-release: cannot tell whether %s comes after %s, the published one stays: %v\n", newer, older, err)
			return false
		}
		if n == older {
			return false
		}
		err = git(ctx, dir, "merge-base", "--is-ancestor", older, n).Run()
		var exit *exec.ExitError
		if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) {
			fmt.Fprintf(os.Stderr, "runner-release: git merge-base %s %s: %v\n", older, n, err)
		}
		return err == nil
	}
}

// commitOf is the full id of the commit that is published, "" when the checkout in dir
// cannot tell it. The release goes out then too, but as urgent it does not take the place
// of one that was published meanwhile.
func commitOf(ctx context.Context, dir, version string) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	full, err := fullCommit(ctx, dir, version)
	if err != nil {
		fmt.Fprintf(os.Stderr, "runner-release: the full id of %s is not known: %v\n", version, err)
	}
	return full
}

// fullCommit resolves a short id through the objects only: a tag or branch named like
// it must not stand in for the commit. Exactly one commit must have that prefix, and an
// object with it that git cannot read may be a second one.
func fullCommit(ctx context.Context, dir, id string) (string, error) {
	if !commitID.MatchString(id) {
		return "", fmt.Errorf("%q is no commit id", id)
	}
	out, err := git(ctx, dir, "rev-parse", "--disambiguate="+id).Output()
	if err != nil {
		return "", fmt.Errorf("git rev-parse: %w", err)
	}
	var commits []string
	for _, obj := range strings.Fields(string(out)) {
		kind, err := git(ctx, dir, "cat-file", "-t", obj).Output()
		if err != nil {
			return "", fmt.Errorf("read the type of %s: %w", obj, err)
		}
		if strings.TrimSpace(string(kind)) == "commit" {
			commits = append(commits, obj)
		}
	}
	if len(commits) != 1 {
		return "", fmt.Errorf("%d commits start with %s", len(commits), id)
	}
	return commits[0], nil
}

func git(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	return cmd
}
