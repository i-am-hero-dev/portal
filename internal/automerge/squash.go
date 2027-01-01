package automerge

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/taskkey"
)

const (
	// maxTitleRunes bounds the title of a squash commit without its keys.
	maxTitleRunes = 120
	// maxReasonLines bounds one Why or Expected, maxSquashCommits the commits
	// that the body tells about.
	maxReasonLines   = 12
	maxSquashCommits = 30
)

// commitTypes are the known types, the one that says most about a change first:
// a branch with a feat and a fix is a feat.
var commitTypes = []string{"feat", "fix", "perf", "refactor", "revert", "build", "ci", "test", "docs", "chore", "style"}

// explained are the types whose commit has to say why, and what to expect.
var explained = []string{"feat", "fix"}

var (
	subjectRe = regexp.MustCompile(`^([a-z]+)(\([^()]*\))?(!?):\s*(\S.*)$`)
	reasonRe  = regexp.MustCompile(`(?i)^\s*(why|expected):\s*(.*)$`)
	// skipRe are the marks that make GitHub or the commit hook skip a commit. One
	// on a commit of the branch must not keep main from being tested.
	skipRe    = regexp.MustCompile(`(?i)\s*\[(skip[ -]checks|(skip|no) ci|ci skip|skip actions|actions skip)\]`)
	trailerRe = regexp.MustCompile(`^[A-Z][A-Za-z]*(-[A-Za-z]+)+: `)
	// keyEndRe is what follows the summary: "(DEMO-1)", "(#2)".
	keyEndRe = regexp.MustCompile(`(\s*\((#\d+|[A-Z][A-Z0-9]*-\d+)\))+$`)
	// creditRe are the lines of an imported commit (scripts/oss-import.sh) that
	// say where it is from and who wrote it. The next release reads them.
	importedRe = regexp.MustCompile(`(?m)^Imported-from: #\d+\s*$`)
	creditRe   = regexp.MustCompile(`(?m)^(Contribution from @\S+ in \S+\.|(Imported-from|Signed-off-by|Co-authored-by): \S.*)$`)
)

// told is what one commit of the branch says. scope has its brackets, breaking
// is "!" or empty.
type told struct{ kind, scope, breaking, summary, why, expected string }

// subject is "type(scope)!: summary", at most maxTitleRunes long. The summary is
// what gets shorter; a scope that leaves it less than half of the room goes.
func (c *told) subject() string {
	prefix := c.kind + c.scope + c.breaking + ": "
	if len([]rune(prefix)) > maxTitleRunes/2 {
		prefix = c.kind + c.breaking + ": "
	}
	return prefix + cutRunes(c.summary, maxTitleRunes-len([]rune(prefix)))
}

// squashMessage is the text of the one commit that a pull request becomes. The
// git log is the record of why things changed, so it is put together from the
// commits of the branch: type, scope and summary of the leading one (see
// commitTypes), its Why and Expected, then the others. Only the task's own key
// stays a key; another one would tie that task to this commit.
func squashMessage(t *taskmodel.Task, pr int, commits []Commit) Message {
	project, _, _ := strings.Cut(t.Key, "-")
	title := skipRe.ReplaceAllString(taskkey.Mask(strings.Join(strings.Fields(t.Title), " "), project, t.Key), "")
	if title == "" {
		title = t.Key
	}
	all := readCommits(t.Key, commits)
	if len(all) == 0 {
		all = []told{{kind: typeOf(t), summary: title}}
	}
	lead := leading(all)
	first := all[lead]
	if slices.Contains(explained, first.kind) {
		if first.why == "" {
			first.why = title
		}
		if first.expected == "" {
			first.expected = "what " + t.Key + " asks for."
		}
	}
	return Message{
		Title: fmt.Sprintf("%s (%s) (#%d)", first.subject(), t.Key, pr),
		Body:  squashBody(&first, slices.Delete(all, lead, lead+1)) + credit(commits),
	}
}

// BranchMessage is the text that squashMessage makes of the commits alone. What
// they do not say, a type or a reason, is missing in it instead of being taken
// from the task, so the commit hook refuses it: the check of a pull request runs
// the hook over this. key may be empty.
func BranchMessage(key string, pr int, commits []Commit) Message {
	end := fmt.Sprintf(" (#%d)", pr)
	if key != "" {
		end = " (" + key + ")" + end
	}
	all := readCommits(key, commits)
	if len(all) == 0 {
		subject := "no commit"
		for _, c := range commits {
			if !c.Merge {
				subject, _, _ = strings.Cut(c.Message, "\n")
				break
			}
		}
		// Not one that the hook lets through for its first word, such as "Merge".
		return Message{Title: "without a type: " + strings.TrimSpace(skipRe.ReplaceAllString(subject, "")) + end}
	}
	lead := leading(all)
	first := all[lead]
	return Message{Title: first.subject() + end, Body: squashBody(&first, slices.Delete(all, lead, lead+1)) + credit(commits)}
}

// readCommits reads the commits of a branch; merges and those without a known
// type say nothing. Keys of other tasks and marks that skip CI are taken out.
func readCommits(key string, commits []Commit) []told {
	project, _, _ := strings.Cut(key, "-")
	var all []told
	for _, c := range commits {
		if got, ok := readCommit(skipRe.ReplaceAllString(taskkey.Mask(c.Message, project, key), ""), key); ok && !c.Merge {
			all = append(all, got)
		}
	}
	return all
}

// leading is the index of the commit that says most about the change.
func leading(all []told) int {
	lead := 0
	for i := range all {
		if slices.Index(commitTypes, all[i].kind) < slices.Index(commitTypes, all[lead].kind) {
			lead = i
		}
	}
	return lead
}

// credit is the end of the body when the branch holds an imported contribution.
// GitHub makes the one who opened the pull request the author of the squash commit;
// the contributor stays as its co-author.
func credit(commits []Commit) string {
	var lines []string
	for _, c := range commits {
		msg := strings.ReplaceAll(c.Message, "\r\n", "\n")
		if c.Merge || !importedRe.MatchString(msg) {
			continue
		}
		for _, l := range creditRe.FindAllString(msg, -1) {
			if !slices.Contains(lines, l) {
				lines = append(lines, l)
			}
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n\n" + strings.Join(lines, "\n")
}

func squashBody(first *told, rest []told) string {
	var b strings.Builder
	reasons := func(c *told, indent string) {
		if c.why != "" {
			b.WriteString(indent + "Why: " + strings.ReplaceAll(c.why, "\n", "\n"+indent) + "\n")
		}
		if c.expected != "" {
			b.WriteString(indent + "Expected: " + strings.ReplaceAll(c.expected, "\n", "\n"+indent) + "\n")
		}
	}
	reasons(first, "")
	for i := range rest {
		if i == maxSquashCommits {
			fmt.Fprintf(&b, "\nand %d more commits\n", len(rest)-i)
			break
		}
		b.WriteString("\n- " + rest[i].subject() + "\n")
		reasons(&rest[i], "  ")
	}
	return strings.TrimSpace(b.String())
}

// readCommit reads a commit message; ok is false when its subject has no known
// type, such as that of a merge or a fixup.
func readCommit(msg, key string) (c told, ok bool) {
	lines := strings.Split(strings.ReplaceAll(msg, "\r\n", "\n"), "\n")
	subject := strings.TrimSpace(lines[0])
	subject = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(subject, "["+key+"]"), key+" "))
	m := subjectRe.FindStringSubmatch(subject)
	if m == nil || !slices.Contains(commitTypes, m[1]) {
		return c, false
	}
	c = told{kind: m[1], scope: m[2], breaking: m[3], summary: strings.TrimSpace(keyEndRe.ReplaceAllString(m[4], ""))}
	if c.summary == "" {
		c.summary = m[4]
	}
	// A reason goes on until an empty line, a trailer or the other reason.
	var into *string
	n := 0
	for _, l := range lines[1:] {
		text := strings.TrimSpace(l)
		if r := reasonRe.FindStringSubmatch(l); r != nil {
			into, n, text = &c.why, 0, strings.TrimSpace(r[2])
			if strings.EqualFold(r[1], "expected") {
				into = &c.expected
			}
			if text == "" {
				continue // it starts on the next line
			}
		}
		// A line with # in front is a comment to git and to the commit hook.
		if text == "" || trailerRe.MatchString(text) || strings.HasPrefix(text, "#") {
			into = nil
			continue
		}
		if into == nil || n == maxReasonLines {
			continue
		}
		n++
		if *into != "" {
			text = "\n" + text
		}
		*into += text
	}
	return c, true
}

// typeOf is the commit type of a task whose commits name none.
func typeOf(t *taskmodel.Task) string {
	switch t.Type {
	case taskmodel.TypeBug:
		return "fix"
	case taskmodel.TypeFeature:
		return "feat"
	case taskmodel.TypeRefactor, taskmodel.TypeDocs:
		return t.Type
	}
	return "chore"
}

// cutRunes shortens s to n runes at most, at the end of a word.
func cutRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	s = string(r[:n-1])
	if i := strings.LastIndex(s, " "); i > n/2 {
		s = s[:i]
	}
	return s + "…"
}
