package views

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTaskSheet_Tabs(t *testing.T) {
	tabs := func(d SheetData) []string {
		var out []string
		for _, m := range regexp.MustCompile(`id="stab-([a-z]+)"`).FindAllStringSubmatch(renderToString(t, TaskSheet(d)), -1) {
			out = append(out, m[1])
		}
		return out
	}
	assert.Equal(t, []string{"activity", "agent", "assistant"}, tabs(SheetData{TaskID: "1", Tab: "activity"}))
	assert.Equal(t, []string{"activity", "agent", "sessions", "assistant"}, tabs(SheetData{TaskID: "1", Tab: "activity", Sessions: []SessionRow{{}}}))
}
