package search

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

func task(key, title, desc string, tags ...taskmodel.TagPair) *taskmodel.Task {
	return &taskmodel.Task{ID: bson.NewObjectID(), Key: key, Title: title, Description: desc, Tags: tags}
}

func keys(hits []Hit) []string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.Task.Key)
	}
	return out
}

func TestRank_UkrainianInflectionsMatch(t *testing.T) {
	tasks := []*taskmodel.Task{
		task("H-1", "Семантичний пошук по задачах", ""),
		task("H-2", "Дизайн кнопки", "без пошуку"),
		task("H-3", "Інше", "нічого"),
	}
	hits := Rank("пошуку задачі", tasks, 10)
	assert.Equal(t, []string{"H-1", "H-2"}, keys(hits), "title + both words beats one word in description")
}

func TestRank_KeyAndLimit(t *testing.T) {
	tasks := []*taskmodel.Task{task("HERO-15", "Search", ""), task("HERO-16", "Searching tasks", ""), task("HERO-17", "x", "")}
	assert.Equal(t, []string{"HERO-15"}, keys(Rank("hero-15", tasks, 1)))
	assert.ElementsMatch(t, []string{"HERO-15", "HERO-16"}, keys(Rank("searching", tasks, 10)))
	assert.Empty(t, Rank("  ", tasks, 10))
}

func TestRank_RepeatedWordDoesNotWin(t *testing.T) {
	tasks := []*taskmodel.Task{
		task("A", "Deploy pipeline", ""),
		task("B", "Other", "deploy deploy deploy deploy deploy deploy"),
	}
	assert.Equal(t, "A", Rank("deploy", tasks, 10)[0].Task.Key)
}

func TestSnippet_CutsAroundMatchOnRunes(t *testing.T) {
	long := ""
	for range 60 {
		long += "слово "
	}
	long += "ключ " + long
	got := snippet(long, []string{"ключ"}, 40)
	require.Contains(t, got, "ключ")
	assert.LessOrEqual(t, len([]rune(got)), 42)
	assert.Equal(t, "коротко", snippet("коротко", nil, 40))
}

func TestRelated_SkipsSelfUsesStructureAndThreshold(t *testing.T) {
	person := taskmodel.TagPair{Key: "person", Value: "sasha"}
	me := task("A", "Embeddings for task search", "bge-m3 on cpu", person)
	twin := task("B", "Hybrid search with embeddings", "")
	link := task("C", "Unrelated title", "")
	me.Links = []taskmodel.Link{{URL: "https://x/pr/1", Key: "x/pr/1"}}
	link.Links = []taskmodel.Link{{URL: "https://x/pr/1", Key: "x/pr/1"}}
	weak := task("D", "Fix login", "", person) // one shared tag < threshold
	got := Related(me, []*taskmodel.Task{me, twin, link, weak}, 5)
	assert.ElementsMatch(t, []string{"B", "C"}, keys(got))
	assert.Len(t, Related(me, []*taskmodel.Task{me, twin, link}, 1), 1)
}

func TestMatches_EveryWordAnyForm(t *testing.T) {
	tk := task("H-1", "Семантичний пошук", "по задачах")
	assert.True(t, Matches("пошуку задачі", tk))
	assert.False(t, Matches("пошуку кнопки", tk))
	assert.True(t, Matches("", tk))
}

func TestRelated_OneSharedWordIsNotEnough(t *testing.T) {
	me := task("A", "не можу вставити скрін з телефону", "при створенні задачі")
	one := task("B", "Спитати DevOps про створення мікросервісу", "")
	two := task("C", "Вставити скрін у задачу", "")
	assert.Equal(t, []string{"C"}, keys(Related(me, []*taskmodel.Task{one, two}, 5)))
}

func TestRank_ShortStemNeedsExactWord(t *testing.T) {
	tasks := []*taskmodel.Task{task("A", "можливо колись", ""), task("B", "не можу", "")}
	assert.Equal(t, []string{"B"}, keys(Rank("можу", tasks, 5)))
}
