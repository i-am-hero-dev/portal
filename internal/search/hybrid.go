package search

import (
	"math"
	"slices"
	"sort"

	taskmodel "iamhero.dev/internal/task/model"
)

// Fusion settings (HERO-104). Starting values; HERO-106 measures and tunes them.
const (
	// rrfK is the Reciprocal Rank Fusion constant: a task's
	// fused score is the sum of 1/(k+rank) over the lists it appears in.
	rrfK = 60
	// MinQueryCosine drops vector hits too far from the query. bge-m3 puts
	// unrelated short texts around 0.3–0.45.
	MinQueryCosine = 0.45
	// MinRelatedZ: a neighbour counts as related when its cosine stands out
	// from the rest of the tenant's tasks by this many standard deviations.
	// A fixed cosine does not work for bge-m3: the true neighbour of one task can score
	// below the noise of another. z ≥ 2.3 kept the right ones in a measured set of tasks.
	MinRelatedZ = 2.3
	// minVectorsForZ: with fewer vectors the spread says nothing; use keywords.
	minVectorsForZ = 10
	// Structural ties add to z: subtasks of one parent and tasks sharing a
	// link are related even when their wording differs (a task and its
	// subtask can have z ≈ 1).
	zFamily = 2.0
	zLink   = 3.0
)

// Vectors maps task id hex to its embedding; tasks without one are missing.
type Vectors map[string][]float32

// Cosine is the cosine similarity of two vectors; 0 when either is empty or
// their sizes differ (a vector from another model).
func Cosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// byVector ranks tasks by cosine to v, keeping those at or above min.
func byVector(v []float32, tasks []*taskmodel.Task, vecs Vectors, minCos float64) []Hit {
	if len(v) == 0 {
		return nil
	}
	var hits []Hit
	for _, t := range tasks {
		if c := Cosine(v, vecs[t.ID.Hex()]); c >= minCos {
			hits = append(hits, Hit{Task: t, Score: c})
		}
	}
	sortHits(hits)
	return hits
}

// fuse merges ranked lists with RRF. The first list's snippet is kept, so a
// keyword hit still shows where the word was found.
func fuse(limit int, lists ...[]Hit) []Hit {
	type acc struct {
		hit   Hit
		score float64
	}
	byID := map[string]*acc{}
	var order []string
	for _, list := range lists {
		for rank, h := range list {
			id := h.Task.ID.Hex()
			a, ok := byID[id]
			if !ok {
				a = &acc{hit: h}
				byID[id] = a
				order = append(order, id)
			}
			a.score += 1.0 / float64(rrfK+rank+1)
		}
	}
	out := make([]Hit, 0, len(order))
	for _, id := range order {
		a := byID[id]
		a.hit.Score = math.Round(a.score*10000) / 10000
		out = append(out, a.hit)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Hybrid ranks tasks for query by keywords and, when qvec is set, by meaning,
// fused with RRF. Without qvec (embedder down) it is exactly Rank.
func Hybrid(query string, qvec []float32, tasks []*taskmodel.Task, vecs Vectors, limit int) []Hit {
	if len(qvec) == 0 {
		return Rank(query, tasks, limit)
	}
	kw := Rank(query, tasks, len(tasks))
	sem := byVector(qvec, tasks, vecs, MinQueryCosine)
	hits := fuse(limit, kw, sem)
	stems := uniqueStems(tokenize(query))
	for i := range hits {
		if hits[i].Snippet == "" {
			hits[i].Snippet = snippet(hits[i].Task.Description, stems, SnippetRunes)
		}
	}
	return hits
}

// RelatedHybrid ranks related tasks by meaning: each neighbour's cosine to
// t as a z-score over all of t's neighbours, plus bonuses for a shared parent
// or link, kept when ≥ MinRelatedZ. Without t's vector, or with too few
// vectors to measure a spread, it falls back to keyword Related.
func RelatedHybrid(t *taskmodel.Task, pool []*taskmodel.Task, vecs Vectors, limit int) []Hit {
	tv := vecs[t.ID.Hex()]
	type scored struct {
		task *taskmodel.Task
		cos  float64
	}
	var near []scored
	for _, o := range pool {
		if o.ID == t.ID {
			continue
		}
		if ov := vecs[o.ID.Hex()]; len(ov) > 0 && len(tv) > 0 {
			near = append(near, scored{task: o, cos: Cosine(tv, ov)})
		}
	}
	if len(near) < minVectorsForZ {
		return Related(t, pool, limit)
	}
	mean, sd := 0.0, 0.0
	for _, n := range near {
		mean += n.cos
	}
	mean /= float64(len(near))
	for _, n := range near {
		sd += (n.cos - mean) * (n.cos - mean)
	}
	sd = math.Sqrt(sd / float64(len(near)))
	if sd == 0 {
		return Related(t, pool, limit)
	}
	var hits []Hit
	for _, n := range near {
		z := (n.cos-mean)/sd + structuralZ(t, n.task)
		if z >= MinRelatedZ {
			hits = append(hits, Hit{Task: n.task, Score: math.Round(z*100) / 100})
		}
	}
	sortHits(hits)
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// structuralZ is the z bonus for a shared parent or link.
func structuralZ(a, b *taskmodel.Task) float64 {
	z := 0.0
	for _, la := range a.Links {
		if la.Key != "" && slices.ContainsFunc(b.Links, func(lb taskmodel.Link) bool { return lb.Key == la.Key }) {
			z += zLink
		}
	}
	if a.ParentTaskID != nil && b.ID == *a.ParentTaskID ||
		b.ParentTaskID != nil && a.ID == *b.ParentTaskID ||
		a.ParentTaskID != nil && b.ParentTaskID != nil && *a.ParentTaskID == *b.ParentTaskID {
		z += zFamily
	}
	return z
}

// FuseMeaning fuses keyword hits with a stored meaning ranking (tasks best
// first, ranked earlier in the background) by RRF, like Hybrid does with a
// live query vector. Meaning-only hits get a snippet around the query words.
func FuseMeaning(query string, keyword []Hit, byMeaning []*taskmodel.Task, limit int) []Hit {
	query, status := SplitStatus(query)
	byMeaning = InStatus(byMeaning, status)
	if len(byMeaning) == 0 {
		if len(keyword) > limit {
			return keyword[:limit]
		}
		return keyword
	}
	sem := make([]Hit, len(byMeaning))
	for i, t := range byMeaning {
		sem[i] = Hit{Task: t}
	}
	hits := fuse(limit, keyword, sem)
	stems := uniqueStems(tokenize(query))
	for i := range hits {
		if hits[i].Snippet == "" {
			hits[i].Snippet = snippet(hits[i].Task.Description, stems, SnippetRunes)
		}
	}
	return hits
}
