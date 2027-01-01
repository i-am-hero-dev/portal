package runnercli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// browserNetwork is the compose network of a browser check: internal, so
// nothing in it reaches the host's network or the internet.
const browserNetwork = "iamhero_check"

// composeOverride is the file the runner puts after the repo's compose file
// (docker compose -f repo.yaml -f override.yaml): every service loses its
// published ports and its own networks, joins only the internal network that
// the runner made (network), and
// gets the memory cap; a service with a build: builds with no network (its
// RUN steps are the agent's code as well). !reset and !override need Compose 2.24.4 or newer.
// Service names come from checkCompose, which allows only [a-z0-9_-], so
// they go into the text as they are.
func composeOverride(info composeInfo, memory, network string, mocks *checkMocks) string {
	var b strings.Builder
	b.WriteString("services:\n")
	var perService, mocksSvc string
	if mocks != nil { // HERO-307: proxy env and CA for every service, mockapot as one more
		perService, mocksSvc = mocks.composeMocks(info.Services)
	}
	for _, s := range info.Services {
		fmt.Fprintf(&b, "  %s:\n    ports: !reset []\n    networks: !override [%s]\n    mem_limit: %s\n    oom_score_adj: %s\n", s, browserNetwork, memory, checkOOMScore)
		if info.Built[s] {
			b.WriteString("    build: {network: none}\n")
		}
		b.WriteString(perService)
	}
	b.WriteString(mocksSvc)
	fmt.Fprintf(&b, "networks:\n  %s:\n    external: true\n    name: %s\n", browserNetwork, network)
	return b.String()
}

// checkBindSources refuses a bind source, env file or build context that is
// a symlink, or under one, in the run folder: the compose file is the
// default branch's, but the folder is the agent's, and a link there would
// bind any file of the host.
func checkBindSources(folder string, paths []string) error {
	for _, p := range paths {
		if p == "." {
			continue
		}
		cur := folder
		for _, part := range strings.Split(p, "/") {
			cur = filepath.Join(cur, part)
			fi, err := os.Lstat(cur) //nolint:gosec // G703: a checked relative path in the run folder
			if os.IsNotExist(err) {
				break // compose creates a missing bind folder inside the repo
			}
			if err != nil {
				return fmt.Errorf("compose path %s: %w", p, err)
			}
			if fi.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("compose path %s goes through a link in the run folder", p)
			}
		}
	}
	return nil
}
