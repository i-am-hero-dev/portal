package search

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
)

func TestCosine(t *testing.T) {
	assert.InDelta(t, 1.0, Cosine([]float32{1, 2}, []float32{2, 4}), 1e-9)
	assert.InDelta(t, 0.0, Cosine([]float32{1, 0}, []float32{0, 1}), 1e-9)
	assert.Zero(t, Cosine([]float32{1}, []float32{1, 2}), "other model, other size")
	assert.Zero(t, Cosine(nil, []float32{1}))
}

func TestHybrid_FindsByMeaningWithoutSharedWords(t *testing.T) {
	a := task("A", "Скріншот з айфона не вставляється", "")
	b := task("B", "Deploy pipeline", "")
	vecs := Vectors{a.ID.Hex(): {1, 0}, b.ID.Hex(): {0, 1}}
	got := Hybrid("paste screenshot on phone", []float32{0.9, 0.1}, []*taskmodel.Task{a, b}, vecs, 5)
	assert.Equal(t, []string{"A"}, keys(got), "B is below the cosine floor")
}

func TestHybrid_NoQueryVectorIsKeywordRank(t *testing.T) {
	tasks := []*taskmodel.Task{task("A", "deploy", ""), task("B", "other", "")}
	assert.Equal(t, keys(Rank("deploy", tasks, 5)), keys(Hybrid("deploy", nil, tasks, nil, 5)))
}

func TestHybrid_BothListsRankFirst(t *testing.T) {
	a := task("A", "deploy pipeline", "")
	b := task("B", "deploy", "")
	c := task("C", "release to prod", "")
	vecs := Vectors{a.ID.Hex(): {1, 0}, b.ID.Hex(): {0, 1}, c.ID.Hex(): {0.95, 0.05}}
	got := Hybrid("deploy pipeline", []float32{1, 0}, []*taskmodel.Task{a, b, c}, vecs, 5)
	assert.Equal(t, "A", got[0].Task.Key, "top in both lists")
	assert.ElementsMatch(t, []string{"A", "B", "C"}, keys(got))
}

func TestRelatedHybrid_ZScoreKeepsTheOneThatStandsOut(t *testing.T) {
	me := task("ME", "вставити скрін з телефону", "")
	pool := make([]*taskmodel.Task, 0, 14)
	pool = append(pool, me)
	vecs := Vectors{me.ID.Hex(): {1, 0}}
	// 12 neighbours of noise around cos 0.44 and one true neighbour at 0.9.
	for i := range 12 {
		n := task(fmt.Sprintf("N%d", i), "noise", "")
		pool = append(pool, n)
		vecs[n.ID.Hex()] = []float32{0.44 + float32(i%3)*0.01, 0.9}
	}
	near := task("NEAR", "Attach screenshots", "")
	pool = append(pool, near)
	vecs[near.ID.Hex()] = []float32{0.95, 0.3}
	assert.Equal(t, []string{"NEAR"}, keys(RelatedHybrid(me, pool, vecs, 5)))
}

func TestRelatedHybrid_SiblingGetsFamilyBonusAndFewVectorsFallBack(t *testing.T) {
	parent := task("P", "Semantic search", "")
	me := task("ME", "Step 1 keyword", "")
	sib := task("SIB", "Step 2 embeddings", "")
	me.ParentTaskID, sib.ParentTaskID = &parent.ID, &parent.ID
	pool := make([]*taskmodel.Task, 0, 14)
	pool = append(pool, me, sib)
	vecs := Vectors{me.ID.Hex(): {1, 0}, sib.ID.Hex(): {0.5, 0.86}}
	for i := range 12 {
		n := task(fmt.Sprintf("N%d", i), "noise", "")
		pool = append(pool, n)
		vecs[n.ID.Hex()] = []float32{0.3 + float32(i%4)*0.05, 0.95}
	}
	assert.Equal(t, []string{"SIB"}, keys(RelatedHybrid(me, pool, vecs, 5)))
	assert.Equal(t, keys(Related(me, pool[:2], 5)), keys(RelatedHybrid(me, pool[:2], vecs, 5)), "two vectors: keyword fallback")
}
