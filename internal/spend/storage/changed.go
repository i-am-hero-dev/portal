package storage

import (
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/spend/model"
)

// rowKey is a row as one comparable value.
type rowKey struct {
	project, task bson.ObjectID
	hour          time.Time
	usd           float64
	tokens        int64
	models        string
}

func keyOf(r *model.HourSpend) rowKey {
	return rowKey{r.ProjectID, r.TaskID, r.Hour.UTC(), r.USD, r.UnpricedTokens, fmt.Sprint(r.Models)}
}

// changedProjects names the projects with a row that is in only one of the lists.
func changedProjects(a, b []model.HourSpend) []bson.ObjectID {
	count := map[rowKey]int{}
	for i := range a {
		count[keyOf(&a[i])]++
	}
	for i := range b {
		count[keyOf(&b[i])]--
	}
	var out []bson.ObjectID
	for r, n := range count {
		if n != 0 && !slices.Contains(out, r.project) {
			out = append(out, r.project)
		}
	}
	return out
}
