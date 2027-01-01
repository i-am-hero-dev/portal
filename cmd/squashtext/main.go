// Command squashtext prints the message of the one commit that a pull request
// becomes, made from the commits of its branch alone. It reads them from standard
// input, the oldest first, as this prints them:
//
//	git log -z --reverse --format='%P%n%B' main..branch
//
// scripts/pr-check.sh runs the commit hook over the result.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"iamhero.dev/internal/automerge"
)

func main() {
	key := flag.String("key", "", "key of the task, such as DEMO-1")
	pr := flag.Int("pr", 0, "number of the pull request")
	flag.Parse()
	log, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "squashtext: read the commits:", err)
		os.Exit(1)
	}
	m := automerge.BranchMessage(*key, *pr, readLog(string(log)))
	if _, err := fmt.Fprintf(os.Stdout, "%s\n\n%s\n", m.Title, m.Body); err != nil {
		os.Exit(1)
	}
}

// readLog: the first line of a commit names its parents, a merge has several.
func readLog(log string) []automerge.Commit {
	var out []automerge.Commit
	for c := range strings.SplitSeq(log, "\x00") {
		if strings.TrimSpace(c) == "" {
			continue
		}
		parents, msg, _ := strings.Cut(c, "\n")
		out = append(out, automerge.Commit{Message: strings.TrimSpace(msg), Merge: len(strings.Fields(parents)) > 1})
	}
	return out
}
