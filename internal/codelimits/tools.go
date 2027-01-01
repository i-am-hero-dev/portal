package codelimits

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

const (
	// toolList holds what the MCP server tells agents of each tool, a file for each. A
	// test of the server keeps it true (see StaleToolList).
	toolList  = "internal/mcpserver/testdata/tools/"
	skillFile = "plugin/plugins/iamhero/skills/iamhero-work/SKILL.md"
)

var reason = regexp.MustCompile(`(?m)^Skill-Unchanged:[ \t]*\S.{9,}$`)

// skill: a change of what agents see of the MCP tools also changes the skill they read, or
// a commit of the branch says why it does not. Branches land as one commit, so it looks at
// the whole branch.
func (d *diff) skill() ([]string, error) {
	first, err := git(d.root, "ls-tree", "--name-only", d.from, "--", toolList)
	if err != nil || first == "" { // the change that brings the list
		return nil, err
	}
	changed := ""
	for i := range d.files {
		p := d.files[i].path
		if !strings.HasPrefix(p, toolList) {
			continue
		}
		other, err := d.changed(p)
		if err != nil {
			return nil, err
		}
		if other {
			changed = strings.TrimSuffix(strings.TrimPrefix(p, toolList), ".txt")
			break
		}
	}
	if changed == "" {
		return nil, nil
	}
	old, had, err := d.before(skillFile)
	if err != nil {
		return nil, err
	}
	raw, err := readFile(d.root, skillFile)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	now := string(raw)
	if !had && now == "" {
		return nil, nil // not in the public repository
	}
	if words(now) != "" && words(now) != words(old) {
		return nil, nil
	}
	log, err := git(d.root, "log", "--format=%B", d.from+"..HEAD")
	if err != nil || reason.MatchString(log) {
		return nil, err
	}
	return []string{fmt.Sprintf("what agents see of %s changed (%s%s.txt): change %s too. When they need not know, a commit says why on a line of its own, in 10 characters or more: \"Skill-Unchanged: <reason>\"", changed, toolList, changed, skillFile)}, nil
}
