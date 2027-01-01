package search

import (
	"math"
	"slices"
	"sort"

	taskmodel "iamhero.dev/internal/task/model"
)

// Field weights: a word in the title says far more about a task than the same
// word deep in its description.
const (
	weightKey   = 5.0 // "hero-15" typed as a query
	weightTitle = 3.0
	weightTag   = 2.0
	weightDesc  = 1.0
	// SnippetRunes caps the description preview returned per hit, so a result
	// list stays small; get_task gives the full text.
	SnippetRunes = 200
)

// Hit is one ranked task with its score and a short preview.
type Hit struct {
	Task    *taskmodel.Task
	Score   float64
	Snippet string
	// Matched is how many distinct query words the task contains.
	Matched int
}

// doc is a task split into tokens once per search.
type doc struct {
	key   []string
	title []string
	tags  []string
	desc  []string
}

func newDoc(t *taskmodel.Task) doc {
	d := doc{key: tokenize(t.Key), title: tokenize(t.Title), desc: tokenize(t.Description)}
	for _, tg := range t.Tags {
		d.tags = append(d.tags, tokenize(tg.Key+" "+tg.Value)...)
	}
	return d
}

// Rank scores tasks against query and returns the best limit hits, best first.
// Every word counts via idf (rare words weigh more), and the total is scaled
// by the share of query words the task matched, so a task with all the words
// beats one that repeats a single word. Tasks matching no word are dropped.
//
// A query may name a status ("status:hold import"); alone it lists every task
// with that status, the last changed first.
func Rank(query string, tasks []*taskmodel.Task, limit int) []Hit {
	words, status := SplitStatus(query)
	tasks = InStatus(tasks, status)
	stems := uniqueStems(tokenize(words))
	if status != "" && len(stems) == 0 {
		return unranked(tasks, limit)
	}
	hits := rankTasks(stems, tasks, limit, true)
	for i := range hits {
		hits[i].Snippet = snippet(hits[i].Task.Description, stems, SnippetRunes)
	}
	return hits
}

func unranked(tasks []*taskmodel.Task, limit int) []Hit {
	hits := make([]Hit, 0, len(tasks))
	for _, t := range tasks {
		hits = append(hits, Hit{Task: t, Snippet: snippet(t.Description, nil, SnippetRunes)})
	}
	sortHits(hits)
	return hits[:min(len(hits), max(limit, 0))]
}

// rankTasks is Rank without the snippets, which cost more than the ranking and
// only a result list shows. The coverage scaling is optional: Related builds a
// long query from a task's own text, where matching a few of its words is
// already a lot.
func rankTasks(stems []string, tasks []*taskmodel.Task, limit int, coverage bool) []Hit {
	if len(stems) == 0 || limit <= 0 {
		return nil
	}
	m := newMatcher(stems)
	scores := make([][]float64, len(tasks))
	df := make([]int, len(stems))
	for i, t := range tasks {
		scores[i] = m.scores(newDoc(t))
		for j, sc := range scores[i] {
			if sc > 0 {
				df[j]++
			}
		}
	}
	idf := make([]float64, len(stems))
	for j := range stems {
		idf[j] = math.Log(1 + float64(len(tasks)+1)/float64(df[j]+1))
	}
	var hits []Hit
	for i, t := range tasks {
		total, matched := 0.0, 0
		for j, sc := range scores[i] {
			if sc > 0 {
				total += sc * idf[j]
				matched++
			}
		}
		if matched == 0 {
			continue
		}
		if coverage {
			total *= float64(matched) / float64(len(stems))
		}
		hits = append(hits, Hit{Task: t, Score: round2(total), Matched: matched})
	}
	sortHits(hits)
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// sortHits orders by score, then by most recently updated (stable for ties).
func sortHits(hits []Hit) {
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Task.UpdatedAt.After(hits[j].Task.UpdatedAt)
	})
}

func uniqueStems(toks []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range toks {
		s := stem(t)
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

// Matches reports whether t contains every word of query (any word form), the
// filter behind the list pages' search box. Every word, not any: typing more
// words narrows the list, as people expect from a filter. "status:hold" keeps the
// tasks with that status.
func Matches(query string, t *taskmodel.Task) bool {
	words, status := SplitStatus(query)
	if status != "" && t.Status != status {
		return false
	}
	stems := uniqueStems(tokenize(words))
	if len(stems) == 0 {
		return true
	}
	return !slices.Contains(newMatcher(stems).scores(newDoc(t)), 0)
}
