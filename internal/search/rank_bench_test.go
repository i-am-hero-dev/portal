package search

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

var benchWords = strings.Fields(`сесія проєкт черга повідомлення перевірка сторінка відповідь власник агент запуск
	помилка кнопка список рядок таблиця кеш сервер база запит індекс час ліміт тест звіт план код мова дія
	session project queue message review page answer owner agent runner error button list row table cache server
	database query index time limit test report plan code git api url log job run fix add new old set get
	щоб бути має вже ще тут там коли який`)

// benchPool is a pool as large as one search gets: n tasks of about 200 words.
func benchPool(n int) []*taskmodel.Task {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // repeatable sample data
	text := func(words int) string {
		out := make([]string, words)
		for i := range out {
			out[i] = benchWords[r.IntN(len(benchWords))]
			if r.IntN(3) == 0 {
				out[i] += fmt.Sprintf("%c%d", 'a'+rune(r.IntN(26)), r.IntN(500))
			}
		}
		return strings.Join(out, " ")
	}
	pool := make([]*taskmodel.Task, n)
	for i := range pool {
		pool[i] = &taskmodel.Task{ID: bson.NewObjectID(), Key: fmt.Sprintf("DEMO-%d", i), Title: text(8), Description: text(200)}
	}
	return pool
}

func BenchmarkRelated(b *testing.B) {
	pool := benchPool(300)
	for b.Loop() {
		Related(pool[0], pool, 5)
	}
}

func BenchmarkRank(b *testing.B) {
	pool := benchPool(300)
	for b.Loop() {
		Rank("черга повідомлень агента api run", pool, 20)
	}
}
