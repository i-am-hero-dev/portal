package tasktier_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/tasktier"
)

func wholeDiffFile(value, paths string) []byte {
	return []byte("tiers:\n  - name: text\n    whole_diff: " + value + "\n" + paths)
}

// Every spelling counts the same, read and after a save: true keeps a mixed diff out.
func TestParseYAML_EveryYAMLSpellingOfABoolean(t *testing.T) {
	const paths = "    paths: [\"**/*.md\"]\n"
	for value, want := range map[string]bool{"true": true, "True": true, "TRUE": true, "false": false, "False": false, "FALSE": false} {
		set, issues := tasktier.ParseYAML(wholeDiffFile(value, paths))
		require.Empty(t, issues, value)
		again, issues := tasktier.ParseYAML(tasktier.MarshalYAML(set))
		require.Empty(t, issues, value)
		for when, s := range map[string]tasktier.Set{"read": set, "after a save": again} {
			assert.Equal(t, want, s[0].WholeDiff, "%s %s", value, when)
			assert.Equal(t, !want, len(tasktier.Classify([]string{"README.md", "a.go"}, s).Names) == 1, "%s %s: a mixed diff", value, when)
			assert.Equal(t, []string{"text"}, tasktier.Classify([]string{"README.md"}, s).Names, "%s %s: a text diff", value, when)
		}

		_, issues = tasktier.ParseYAML(wholeDiffFile(value, ""))
		if want {
			require.NotEmpty(t, issues, value)
			assert.Contains(t, issues[0].Message, "needs paths", value)
		} else {
			assert.Empty(t, issues, value)
		}
	}
}

func TestParseYAML_ABooleanThatIsNoneIsRefused(t *testing.T) {
	for _, value := range []string{"!!bool invalid", "!!bool yes", "!!bool tRue", "\"true\"", "1"} {
		for _, paths := range []string{"", "    paths: [\"**/*.md\"]\n"} {
			set, issues := tasktier.ParseYAML(wholeDiffFile(value, paths))
			assert.Nil(t, set, value)
			require.NotEmpty(t, issues, value)
			assert.Equal(t, "must be true or false", issues[0].Message, value)
		}
	}
}
