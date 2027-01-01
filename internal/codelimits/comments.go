package codelimits

import (
	"cmp"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// commented says whether the comments of a file are checked.
func commented(file string) bool {
	return slices.Contains([]string{".go", ".templ", ".js", ".css"}, path.Ext(file)) && !strings.HasSuffix(file, "_templ.go") && !strings.HasSuffix(file, ".min.js")
}

var keyRe = regexp.MustCompile(`\b([A-Z][A-Z0-9]+)-[0-9]+\b`)

// noTask are words that look like the project of a task key: standards, models, and the
// made-up projects of examples.
var noTask = []string{"ACME", "AES", "CVE", "DEMO", "GPT", "HS", "HTTP", "ISO", "KEY", "RFC", "TLS", "X86", "SHA2", "SHA3", "SHA", "UTF", "WORK"}

func taskKey(text string) string {
	for _, m := range keyRe.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(noTask, m[1]) {
			return m[0]
		}
	}
	return ""
}

// checkComments limits Go comments and rejects new task keys.
// A moved task key counts as old only once across all changed files.
func (d *diff) checkComments() ([]string, error) {
	type spot struct {
		line
		path string
	}
	had := map[string]int{}
	var stayed, added []spot
	var out []string
	for i := range d.files {
		f := &d.files[i]
		if !commented(f.path) {
			continue
		}
		old, _, err := d.before(f.path)
		if err != nil {
			return nil, err
		}
		for _, text := range commentLines(f.path, []byte(old)) {
			had[words(text)]++
		}
		raw, err := readFile(d.root, f.path)
		if gone(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, commentSizeChanges(f.path, old, raw)...)
		for no, text := range commentLines(f.path, raw) {
			if text = words(text); taskKey(text) == "" {
				continue
			}
			p := spot{line{text, no}, f.path}
			if slices.ContainsFunc(f.added, func(l line) bool { return l.No == no }) {
				added = append(added, p)
			} else {
				stayed = append(stayed, p)
			}
		}
	}
	order := func(a, b spot) int {
		return cmp.Or(strings.Compare(a.path, b.path), cmp.Compare(a.No, b.No))
	}
	slices.SortFunc(stayed, order)
	slices.SortFunc(added, order)
	// A line that stayed stands for itself first. It is new when it was no comment before.
	for _, p := range slices.Concat(stayed, added) {
		if had[p.Text]--; had[p.Text] < 0 {
			out = append(out, fmt.Sprintf("%s:%d: the comment names the task %s: say why in words, the key goes into the commit message", p.path, p.No, taskKey(p.Text)))
		}
	}
	return out, nil
}

// words is a text without the differences in its spaces.
func words(text string) string { return strings.Join(strings.Fields(text), " ") }
