package mcpserver

import (
	"strings"

	taskmodel "iamhero.dev/internal/task/model"
)

// newestReviews are the structured reviews of a task, newest first.
func newestReviews(all []*taskmodel.Comment) []ReviewView {
	var out []ReviewView
	for i := len(all) - 1; i >= 0 && len(out) < maxReviews; i-- {
		if c := all[i]; c.Review != nil {
			cv := commentView(c)
			v := reviewView(c.ID.Hex(), cv.By, cv.ByType, c.CreatedAt, c.Review)
			_, v.session, _ = strings.Cut(c.AuthorID, "#")
			out = append(out, v)
		}
	}
	return out
}
