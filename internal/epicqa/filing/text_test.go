package filing

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/pkg/utc"
)

// The longest gap: its reason and what was tried are cut to their limits by characters,
// never inside one, and the text of the model stays as it is (the page escapes it).
func TestQuestion_TheLongestGapIsCutByCharacters(t *testing.T) {
	long := strings.Repeat("ї", 3990) + "<b>x</b>"
	fd := &model.Finding{Kind: model.KindGap, Key: "DEMO-1/gap/S1/who", Role: "owner", Step: strings.Repeat("щ", 300), Item: "S1",
		What: long, Evidence: long, Question: strings.Repeat("я", 300), Proposal: strings.Repeat("є", 300)}
	q := Question(&model.Round{Number: 2}, fd, 7, utc.Now())
	assert.Equal(t, "Q7", q.ID)
	assert.Equal(t, fd.Key, q.Gap)
	assert.Equal(t, maxWhy, utf8.RuneCountInString(q.Why))
	assert.Equal(t, maxTried, utf8.RuneCountInString(q.Tried))
	for _, s := range []string{q.Why, q.Tried, q.Text, q.Recommended} {
		assert.True(t, utf8.ValidString(s))
	}
	assert.Equal(t, 300, utf8.RuneCountInString(q.Text))
}

func TestCut(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{
		{"abc", 3, "abc"},
		{"abcd", 3, "ab…"},
		{"їїї", 3, "їїї"},
		{"їїїї", 3, "її…"},
		{"", 3, ""},
	} {
		assert.Equal(t, c.want, cut(c.in, c.n), c.in)
	}
}

// The task of a defect names who, what was done, the contract line, what was seen, the
// evidence and the epic.
func TestDescription_HasEverythingOfTheFinding(t *testing.T) {
	fd := &model.Finding{Kind: model.KindDefect, Role: "member", Step: "saved an empty title", Item: "S1", Issue: "empty-title", What: "it was kept", Evidence: "POST /prices 201"}
	r := &model.Round{Number: 3, EpicKey: "DEMO-1", SHA: "a1b2c3d4e5f6"}
	d := Description(r, fd, "https://hub.example")
	for _, s := range []string{"member", "saved an empty title", "S1", "it was kept", "POST /prices 201", "https://hub.example/t/DEMO-1", "`a1b2c3d4`"} {
		assert.Contains(t, d, s)
	}
	assert.Equal(t, "QA DEMO-1: empty-title", Title(r, fd))
}
