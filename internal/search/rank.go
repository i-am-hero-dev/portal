package search

import (
	"math"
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
	// list stays small; get_task gives the full text (gandalf pattern).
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
	task  *taskmodel.Task
	key   []string
	title []string
	tags  []string
	desc  []string
}

func newDoc(t *taskmodel.Task) doc {
	d := doc{task: t, key: tokenize(t.Key), title: tokenize(t.Title), desc: tokenize(t.Description)}
	for _, tg := range t.Tags {
		d.tags = append(d.tags, tokenize(tg.Key+" "+tg.Value)...)
	}
	return d
}

func count(toks []string, s string) int {
	n := 0
	for _, t := range toks {
		if hasPrefixStem(t, s) {
			n++
		}
	}
	return n
}

// stemScore is how well one query stem matches a doc, before idf.
// Description hits saturate (1 + ln tf), so repeating a word does not win.
func (d doc) stemScore(s string) float64 {
	score := 0.0
	if count(d.key, s) > 0 {
		score += weightKey
	}
	if count(d.title, s) > 0 {
		score += weightTitle
	}
	if count(d.tags, s) > 0 {
		score += weightTag
	}
	if tf := count(d.desc, s); tf > 0 {
		score += weightDesc * (1 + math.Log(float64(tf)))
	}
	return score
}

// Rank scores tasks against query and returns the best limit hits, best first.
// Every word counts via idf (rare words weigh more), and the total is scaled
// by the share of query words the task matched, so a task with all the words
// beats one that repeats a single word. Tasks matching no word are dropped.
func Rank(query string, tasks []*taskmodel.Task, limit int) []Hit {
	return rankTasks(query, tasks, limit, true)
}

// rankTasks is Rank with the coverage scaling optional: Related builds a long query
// from a task's own text, where matching a few of its words is already a lot.
func rankTasks(query string, tasks []*taskmodel.Task, limit int, coverage bool) []Hit {
	stems := uniqueStems(tokenize(query))
	if len(stems) == 0 || limit <= 0 {
		return nil
	}
	docs := make([]doc, len(tasks))
	for i, t := range tasks {
		docs[i] = newDoc(t)
	}
	idf := make(map[string]float64, len(stems))
	for _, s := range stems {
		df := 0
		for _, d := range docs {
			if d.stemScore(s) > 0 {
				df++
			}
		}
		idf[s] = math.Log(1 + float64(len(docs)+1)/float64(df+1))
	}
	var hits []Hit
	for _, d := range docs {
		total, matched := 0.0, 0
		for _, s := range stems {
			if sc := d.stemScore(s); sc > 0 {
				total += sc * idf[s]
				matched++
			}
		}
		if matched == 0 {
			continue
		}
		if coverage {
			total *= float64(matched) / float64(len(stems))
		}
		hits = append(hits, Hit{Task: d.task, Score: round2(total), Snippet: snippet(d.task.Description, stems, SnippetRunes), Matched: matched})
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
// words narrows the list, as people expect from a filter.
func Matches(query string, t *taskmodel.Task) bool {
	stems := uniqueStems(tokenize(query))
	if len(stems) == 0 {
		return true
	}
	d := newDoc(t)
	for _, s := range stems {
		if d.stemScore(s) == 0 {
			return false
		}
	}
	return true
}
