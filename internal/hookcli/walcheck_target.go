package hookcli

import (
	"regexp"
	"slices"
	"strings"
)

var (
	// dryShort matches a cluster of short flags with n in it: -n, -fn, but not
	// -on, where n is the value of -o.
	dryShort = regexp.MustCompile(`^-[A-Za-np-z0-9]*n`)
	// deployTarget is a make target that changes a server; the ones that only
	// look at it are in deployLooks.
	deployTarget = regexp.MustCompile(`^deploy(-[\w.-]+)?$`)
	deployLooks  = []string{"deploy-status", "deploy-health", "deploy-logs", "deploy-ssh", "deploy-build", "deploy-discover"}

	makeValueFlags = []string{"-C", "-f", "-I", "-o", "-W", "--directory", "--file", "--makefile", "--include-dir"}
	// makeNoRun are the flags with which make builds nothing.
	makeNoRun     = []string{"--dry-run", "--just-print", "--recon", "--question", "-q", "--touch", "-t", "--help", "-h", "--version", "-v"}
	gitValueFlags = []string{"-C", "-c", "--git-dir", "--work-tree", "--namespace"}
)

// target is what to look for in a command: word is in every match, and match
// judges a program by its name and arguments.
type target struct {
	word  string
	match func(program string, args []string) bool
}

var (
	deployCall = target{"deploy", func(program string, args []string) bool {
		return (program == "make" || program == "gmake") && isDeploy(args)
	}}
	mergeCall = target{"merge", func(program string, args []string) bool { return program == "gh" && isPRMerge(args) }}
	pushCall  = target{"push", func(program string, args []string) bool { return program == "git" && isPush(args) }}
)

// isPush: args are those of git. The flags before the subcommand are skipped.
func isPush(args []string) bool {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		n := 1
		if slices.Contains(gitValueFlags, args[0]) {
			n = min(2, len(args))
		}
		args = args[n:]
	}
	return len(args) > 0 && args[0] == "push" && !slices.ContainsFunc(args[1:], func(a string) bool {
		return a == "--dry-run" || a == "--help" || a == "-h" || dryShort.MatchString(a)
	})
}

// isPRMerge: args are those of gh. With --auto nothing is merged yet.
func isPRMerge(args []string) bool {
	return len(args) > 1 && args[0] == "pr" && args[1] == "merge" && !slices.ContainsFunc(args[2:], func(a string) bool {
		return a == "--auto" || a == "--disable-auto" || a == "--help" || a == "-h"
	})
}

func isDeploy(args []string) bool {
	deploy := false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case slices.Contains(makeValueFlags, a):
			i++ // its value
		case slices.Contains(makeNoRun, a) || dryShort.MatchString(a):
			return false
		case deployTarget.MatchString(a) && !slices.Contains(deployLooks, a):
			deploy = true
		}
	}
	return deploy
}
