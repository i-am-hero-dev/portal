package formbase

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestChanged(t *testing.T) {
	opened := []Field{{"title", "Old"}, {"about", "line one\nline two"}}
	send := func(now []Field, typed map[string]string) (map[string]*string, string) {
		form := map[string]string{"title": "Old", "about": "line one\r\nline two"}
		for _, b := range Bases(opened) {
			form[b.Name] = b.Value
		}
		for k, v := range typed {
			form[k] = v
		}
		return Changed(now, func(name string) (string, bool) { v, ok := form[name]; return v, ok })
	}
	byAgent := []Field{{"title", "Old"}, {"about", "by an agent"}}

	got, conflict := send(opened, nil)
	assert.Empty(t, got, "line breaks of the browser are no change")
	assert.Empty(t, conflict)

	got, conflict = send(byAgent, map[string]string{"title": "New"})
	assert.Empty(t, conflict)
	assert.Len(t, got, 1, "the text of the agent stays")
	assert.Equal(t, "New", *got["title"])

	got, conflict = send(byAgent, map[string]string{"about": "mine"})
	assert.Nil(t, got)
	assert.Equal(t, "about", conflict)

	got, conflict = send(byAgent, map[string]string{"about": "by an agent"})
	assert.Empty(t, got, "both wrote the same")
	assert.Empty(t, conflict)
}

func TestChanged_WithoutBase(t *testing.T) {
	form := map[string]string{"title": "New"}
	got, conflict := Changed([]Field{{"title", "Old"}, {"about", "text"}}, func(name string) (string, bool) { v, ok := form[name]; return v, ok })
	assert.Empty(t, conflict)
	assert.Len(t, got, 1, "a field that was not sent stays out")
}
