package release

import (
	"maps"
	"slices"
)

// lookups keep what find and ancestors answered: many verdicts are at the same
// few commits.
type lookups struct {
	found map[string]int
	under map[int][]int
	// builtOn says the same as under, by position.
	builtOn map[int][]bool
	// merged are, for each task, the positions of the commits that a pull request of
	// it made, the oldest first. A verdict is about the merges of its own task only.
	merged map[string][]int
}

// indexMerges fills merged.
func (r *reviews) indexMerges(mergeOf map[int][]Merge) {
	r.merged = map[string][]int{}
	for _, i := range slices.Sorted(maps.Keys(mergeOf)) {
		for _, m := range mergeOf[i] {
			if have := r.merged[m.TaskKey]; len(have) == 0 || have[len(have)-1] != i {
				r.merged[m.TaskKey] = append(have, i)
			}
		}
	}
}

// find is Line.Find.
func (r *reviews) find(sha string) int {
	at, known := r.found[sha]
	if !known {
		at = r.line.Find(sha)
		r.found[sha] = at
	}
	return at
}

// ancestors is Line.Ancestors. The answer is shared: only read it.
func (r *reviews) ancestors(pos map[string]int, at int) []int {
	out, known := r.under[at]
	if !known {
		out = r.line.Ancestors(pos, at)
		r.under[at] = out
	}
	return out
}

// has are the positions of ancestors, marked. The answer is shared: only read it.
func (r *reviews) has(pos map[string]int, at int) []bool {
	out, known := r.builtOn[at]
	if !known {
		out = make([]bool, len(r.line.Commits))
		for _, i := range r.ancestors(pos, at) {
			out[i] = true
		}
		r.builtOn[at] = out
	}
	return out
}

// name gives each commit its tasks: the ones its title names, else those whose pull
// request made it. No review has a say in that. It returns the merges by position.
func (r *reviews) name(f *Facts) map[int][]Merge {
	for i := range f.Line.Commits {
		r.tasks = append(r.tasks, slices.Clone(f.Line.Commits[i].Keys))
	}
	mergeOf := map[int][]Merge{}
	for _, m := range f.Merges {
		if i := r.find(m.SHA); i >= 0 {
			mergeOf[i] = append(mergeOf[i], m)
			if len(f.Line.Commits[i].Keys) == 0 && !slices.Contains(r.tasks[i], m.TaskKey) {
				r.tasks[i] = append(r.tasks[i], m.TaskKey)
			}
		}
	}
	r.indexMerges(mergeOf)
	r.onlyOwn(mergeOf)
	for _, keys := range r.tasks {
		r.named = append(r.named, slices.Clone(keys))
	}
	return mergeOf
}
