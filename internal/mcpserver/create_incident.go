package mcpserver

import (
	"regexp"
	"slices"
	"strings"

	taskmodel "iamhero.dev/internal/task/model"
)

// functionWords join or count, so sharing them says nothing about what a task addresses.
var functionWords = wordSet(`
	one two another each every other all some any about after although are because been before
	but can did does from had has have how into its off onto out over per since than that their
	them then there these they this those under until upon via was were what when where which
	while who why will без біля вже від він вона вони все доки його коли між над перед під
	after across against along among around behind below beside between beyond during except inside
	near outside past through throughout toward towards within without
	біля близько вздовж внаслідок всередині замість заради крізь крім навколо окрім поза поміж
	понад попри поруч протягом серед упродовж впродовж щодо
	після поки про усі хоча цей через ще який яка яке які якщо тому той тут там їх її із зі
	один одна одне два дві кожен кожна кожне інший інша інше
	unless whether whereas whilst whenever wherever though once nor yet else otherwise also
	thus hence still either neither both whichever whatever
	щоб аби якби бо адже проте однак зате але або ніби наче немов тобто допоки відколи щойно
	тільки лише оскільки перш ніж хоч
`)

func wordSet(list string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(list) {
		out[w] = true
	}
	return out
}

// qualified is a name in code, such as sync.Once, emitter?. once or `Either` in backticks:
// its parts are no function words. A dot, space and a capital is the end of a sentence.
var qualified = regexp.MustCompile("`[^`\n]+`" + `|[\p{L}\p{N}]+(?:(?:\s*(?:\?\.|->)\s*|\s*\.|::|_)[\p{L}\p{N}]+|\s*\.\s+[\p{Ll}\p{N}][\p{L}\p{N}]*)+`)

func meaningfulWords(title string) []string {
	names := titleWords(strings.Join(qualified.FindAllString(title, -1), " "))
	return slices.DeleteFunc(titleWords(title), func(w string) bool {
		return functionWords[w] && !slices.Contains(names, w)
	})
}

// A citation alone says nothing about which part of the incident a task addresses.
func sameIncident(a, b *taskmodel.Task, refs []string, idx projectIndex) bool {
	if len(refs) == 0 {
		return false
	}
	theirs := references(b, idx)
	common := slices.DeleteFunc(slices.Clone(refs), func(ref string) bool {
		return !slices.ContainsFunc(theirs, func(other string) bool { return sameReference(ref, other) })
	})
	if len(common) == 0 {
		return false
	}
	left := meaningfulWords(withoutReferences(a.Title, idx))
	right := meaningfulWords(withoutReferences(b.Title, idx))
	shared := 0
	for _, word := range left {
		if slices.Contains(right, word) {
			shared++
		}
	}
	if shared < 2 {
		return false
	}
	// A pull request is one change, so two words are enough. A task key is cited more widely:
	// its words also have to cover a third of the shorter title.
	aboutPull := slices.ContainsFunc(common, func(ref string) bool { return strings.Contains(ref, "#") })
	return aboutPull || 3*shared >= min(len(left), len(right))
}
