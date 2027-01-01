package contexts

import (
	"sort"

	"iamhero.dev/internal/search"
)

// WordThreshold: from this share of shared word stems (of name and
// description, over the smaller set) a new context is refused at once as a
// duplicate. It only catches near-copies; contexts that mean the same in
// other words are found in the background by meaning (contextreview).
const WordThreshold = 0.7

// wordDuplicates returns the contexts other than skip whose name and
// description share at least WordThreshold of their word stems with text,
// best first. No embedding call: create_context answers at once.
func wordDuplicates(all []Context, name, description string) []Ranked {
	mine := stemSet(EmbedText(name, description))
	if len(mine) == 0 {
		return nil
	}
	var out []Ranked
	for i := range all {
		c := &all[i]
		if c.Name == name || c.Description == "" {
			continue
		}
		if score := overlap(mine, stemSet(EmbedText(c.Name, c.Description))); score >= WordThreshold {
			out = append(out, Ranked{Context: *c, Score: score})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}

// MeaningDuplicates returns the contexts other than skip that make vector a
// duplicate by cosine of the stored vectors (the same rule the hub used
// inline before: SureThreshold, or Threshold with a Margin). Used by the
// background check, which embeds first.
func MeaningDuplicates(all []Context, vector []float32, skip string) []Ranked {
	return duplicates(rank(all, "", vector, skip))
}

func stemSet(text string) map[string]bool {
	out := map[string]bool{}
	for _, s := range search.Stems(text) {
		out[s] = true
	}
	return out
}

// overlap is the shared stems over the smaller set: a short description
// copied into a longer one still counts.
func overlap(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	shared := 0
	for s := range a {
		if b[s] {
			shared++
		}
	}
	return float64(shared) / float64(min(len(a), len(b)))
}
