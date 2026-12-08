package model

import (
	"fmt"
	"regexp"
	"strings"
)

// RunScopeEntry widens what an agent run on this task may reach through its
// run token (HERO-286). By default a run works on its own task (and
// subtasks) and reads its own project; an entry adds another project, for
// reading or (Write) also for commenting on and creating tasks there. Only
// the owner sets it: an agent that could widen its own next run would make
// the run gate pointless.
type RunScopeEntry struct {
	Project string `bson:"project" json:"project"` // project key, upper case
	Write   bool   `bson:"write"   json:"write"`
}

// maxRunScope caps the entries: a run that needs more than a few projects
// is better run with the owner's own token.
const maxRunScope = 10

var projectKeyRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,15}$`)

// NormalizeRunScope upper-cases keys, merges duplicates (write wins) and
// validates them.
func NormalizeRunScope(in []RunScopeEntry) ([]RunScopeEntry, error) {
	if len(in) > maxRunScope {
		return nil, fmt.Errorf("run scope: at most %d projects", maxRunScope)
	}
	out := make([]RunScopeEntry, 0, len(in))
	idx := map[string]int{}
	for _, e := range in {
		k := strings.ToUpper(strings.TrimSpace(e.Project))
		if !projectKeyRe.MatchString(k) {
			return nil, fmt.Errorf("run scope: %q is not a project key", e.Project)
		}
		if i, ok := idx[k]; ok {
			out[i].Write = out[i].Write || e.Write
			continue
		}
		idx[k] = len(out)
		out = append(out, RunScopeEntry{Project: k, Write: e.Write})
	}
	return out, nil
}
