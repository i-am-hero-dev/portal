package search

import (
	"testing"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
)

func TestSplitStatus(t *testing.T) {
	for query, want := range map[string][2]string{
		"import":                    {"import", ""},
		"status:hold":               {"", "hold"},
		"price Status:Hold import":  {"price import", "hold"},
		"status:in-progress":        {"", "in_progress"},
		"status:":                   {"status:", ""},
		"status: hold":              {"status: hold", ""},
		"status:todo status:review": {"", "review"},
	} {
		words, status := SplitStatus(query)
		assert.Equal(t, want, [2]string{words, status}, query)
	}
}

func TestRank_Status(t *testing.T) {
	held := &taskmodel.Task{Key: "DEMO-1", Title: "Import prices", Status: taskmodel.StatusHold}
	other := &taskmodel.Task{Key: "DEMO-2", Title: "Import orders", Status: taskmodel.StatusTodo}
	lamp := &taskmodel.Task{Key: "DEMO-3", Title: "Lamp", Status: taskmodel.StatusHold}
	keys := func(query string) []string {
		hits := Rank(query, []*taskmodel.Task{held, other, lamp}, 10)
		out := make([]string, 0, len(hits))
		for _, h := range hits {
			out = append(out, h.Task.Key)
		}
		return out
	}
	assert.Equal(t, []string{"DEMO-1", "DEMO-3"}, keys("status:hold"))
	assert.Equal(t, []string{"DEMO-1"}, keys("status:hold import"))
	assert.Empty(t, keys("status:nonsense"))
	assert.True(t, Matches("status:hold lamp", lamp))
	assert.False(t, Matches("status:hold import", other))
	assert.Len(t, FuseMeaning("status:hold", nil, []*taskmodel.Task{held, other}, 10), 1)
}
