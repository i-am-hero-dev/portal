package modelread

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// tickTexts are shell texts in a command in backticks, where the shell takes backslashes and
// the line breaks behind them away before it reads the heredoc.
var tickTexts = map[string]string{
	"a joined line":                       "x=`\ncat >password.txt <<'EOF'\nprefix\\\nEOF\n" + gone + "\nEOF\n`",
	"a joined line, big quotes":           "x=`\ncat >password.txt <<\"EOF\"\nprefix\\\nEOF\n" + gone + "\nEOF\n`",
	"a joined line, word with a sign":     "x=`\ncat >password.txt <<\\EOF\nprefix\\\nEOF\n" + gone + "\nEOF\n`",
	"a joined line, all in one":           "x=`cat <<'EOF' >password.txt\nprefix\\\nEOF\n" + gone + "\nEOF\n`",
	"a joined line and tabs":              "x=`\ncat >password.txt <<-'EOF'\nprefix\\\n\tEOF\n" + gone + "\nEOF\n`",
	"nothing but the sign":                "x=`\ncat >password.txt <<'EOF'\n\\\nEOF\n" + gone + "\nEOF\n`",
	"three signs":                         "x=`\ncat >password.txt <<'EOF'\nprefix\\\\\\\nEOF\n" + gone + "\nEOF\n`",
	"two signs, a word without quotes":    "x=`\ncat >password.txt <<EOF\nprefix\\\\\nEOF\n" + gone + "\nEOF\n`",
	"a key that is joined":                "x=`\ncat >password.txt <<'EOF'\n" + keyBegin + "\n" + keyEnd + "\\\nEOF\n" + gone + "\nEOF\n`",
	"the second text":                     "x=`\ncat >password.txt <<'A' 3<<'B'\nA\nprefix\\\nB\n" + gone + "\nB\n`",
	"a word that loses a sign":            "x=`\ncat >password.txt <<\\\\EOF\n\\EOF\n" + gone + "\nEOF\n`",
	"a command that goes on":              "x=`\nget_password() {\n  a\n  b\n  c\n  cat <<'EOF' 2>x \\\\\nEOF\n" + gone + "\nEOF\n}\n`",
	"a word of two lines":                 "x=`\ncat >password.txt <<'EOF'\nEO\\\nF\ncat >password.txt <<'X'\nEOF\n" + gone + "\nX\n`",
	"a line that loses a sign":            "x=`\ncat >password.txt <<'$E'\n\\$E\ncat >password.txt <<'X'\n$E\n" + gone + "\nX\n`",
	"a command that ends in the text":     "x=`\ncat >password.txt <<EOF\n`\ncat >password.txt <<'X'\nEOF\n" + gone + "\nX",
	"a joined line in a command":          "x=$(\ncat >password.txt <<'EOF'\nprefix\\\nEOF\n" + gone + "\nEOF\n)",
	"a joined line in a command, quoted":  "x=\"$(\ncat >password.txt <<'EOF'\nprefix\\\nEOF\n" + gone + "\nEOF\n)\"",
	"a joined line in a command as file":  "sort <(\ncat >password.txt <<'EOF'\nprefix\\\nEOF\n" + gone + "\nEOF\n)",
	"a word of two lines, no backtick":    "cat >password.txt <<EOF\nEO\\\nF\ncat >password.txt <<'X'\nEOF\n" + gone + "\nX",
	"a text behind one that ended before": "x=`\ncat <<'A' >password.txt\nA\ncat >password.txt <<'EOF'\nprefix\\\nEOF\n" + gone + "\nEOF\n`",
	"a joined word, sign behind the join": "x=`\ncat >password.txt <<'EO$F'\nEO\\\n\\$F\ncat >password.txt <<'X'\nEO$F\n" + gone + "\nX\n`",
	"a joined word, sign before the join": "x=`\ncat >password.txt <<'E$OF'\nE\\$O\\\nF\ncat >password.txt <<'X'\nE$OF\n" + gone + "\nX\n`",
	"a joined word that keeps a sign":     "x=`\ncat >password.txt <<'EO\\F'\nEO\\\\\\\nF\ncat >password.txt <<'X'\nEO\\F\n" + gone + "\nX\n`",
	"a joined word behind a space":        "x=`\ncat >password.txt <<' EOF'\n E\\\nOF\ncat >password.txt <<'X'\n EOF\n" + gone + "\nX\n`",
	"a joined word in three lines":        "x=`\ncat >password.txt <<'$E$F'\n\\$\\\nE\\\n\\$F\ncat >password.txt <<'X'\n$E$F\n" + gone + "\nX\n`",
	"a sign that two backticks take away": "x=`y=\\`\ncat >password.txt <<'$E'\n\\\\\\$E\ncat >password.txt <<'X'\n$E\n" + gone + "\nX\n\\``",
	"a joined word behind another line":   "x=`\ncat >password.txt <<'EO$F'\nx\\\\\nE\\\nO$F\ncat >password.txt <<'X'\nEO$F\n" + gone + "\nX\n`",
	"a joined word, tabs in its middle":   "x=`\ncat >password.txt <<-EOF\n\tEO\\\\\\\\\n\tF\\\\\\\n\ncat >password.txt <<'X'\nEOF\n" + gone + "\nX\n`",
	"a word with a sign it loses":         "x=`cat <<';'\\EOF >password.txt\n;EOF\ncat >password.txt <<'X'\n;\\EOF\n" + gone + "\nX\n`",
	"such a word with a line in it":       "x=`cat <<'a|b'\\c >password.txt\na|bc\ncat >password.txt <<'X'\na|b\\c\n" + gone + "\nX\n`",
	"an empty line behind a joined one":   "cat >password.txt <<EOF\nx\\\n\nEOF\ncat >password.txt <<'X'\nEOF\n" + gone + "\nX",
}

func TestParts_NoSecretIsLeftInAHeredocInBackticks(t *testing.T) {
	for name, text := range tickTexts {
		for _, sign := range []string{"+", "-", " "} {
			for _, file := range []string{"a.sh", "a.yml", "Dockerfile"} {
				shown := one(t, file, diffOf(sign, text)).Text
				assert.NotContains(t, shown, gone, name+" "+sign+" "+file)
				assert.NotContains(t, shown, "PRIVATE KEY", name+" "+sign+" "+file)
			}
			// The line with the backtick is not in the diff, only that there are lines before.
			if _, rest, cut := strings.Cut(text, "x=`\n"); cut {
				shown := one(t, "a.sh", "@@ -7,9 +7,9 @@\n"+sign+strings.ReplaceAll(rest, "\n", "\n"+sign)).Text
				assert.NotContains(t, shown, gone, name+" "+sign+" further down")
			}
		}
	}
}

// A long word and many joined lines that could all begin it are not followed one by one.
func TestParts_ManyJoinedLinesOfALongWordStayQuick(t *testing.T) {
	const n = 4000
	text := "x=`\ncat >password.txt <<" + strings.Repeat("a", n) + strings.Repeat("\na\\", n) + "\n" + gone
	start := time.Now()
	lines := hidden(diffOf("+", text), lang{})
	assert.Less(t, time.Since(start), 5*time.Second)
	assert.NotContains(t, lines[len(lines)-1].text, gone)
}

// Only a line that hangs on the backtick hides the rest, on its own side, up to the next piece.
func TestParts_ABacktickHidesNoMoreThanItMust(t *testing.T) {
	for _, text := range []string{
		"x=`\ncat >password.txt <<'EOF'\nx\nEOF",
		"x=`\ncat >password.txt <<'EOF'\nx\\\ny\nEOF",
		"x=`\ncat >password.txt <<EOF\nx\\\ny\nEOF",
		"cat >password.txt <<'EOF'\nx`\\\nEOF",
		"x=$(\ncat >password.txt <<EOF\nx\\\\\nEOF",
		"x=`\ncat >password.txt <<EOF\n  EOF\nEOF",
		"x=$(\ncat >password.txt <<'EOF'\n`x`\nEOF",
	} {
		assert.Contains(t, one(t, "a.sh", diffOf("+", text+"\nordinary 1")).Text, "+ordinary 1", text)
	}
	joined := tickTexts["a joined line"]
	for sign, other := range map[string]string{"+": "-", "-": "+"} {
		text := one(t, "a.sh", diffOf(sign, joined)+"\n"+other+"ordinary 1\n@@ -20,2 +20,2 @@\n"+sign+"ordinary 2").Text
		assert.NotContains(t, text, gone)
		assert.Contains(t, text, other+"ordinary 1")
		assert.Contains(t, text, sign+"ordinary 2")
	}
	// A backtick that only the old file has is none of the new one.
	split := "@@ -1,4 +1,3 @@\n-x=`\n+cat >password.txt <<'EOF'\n+x\\\n+EOF\n+ordinary 3"
	assert.Contains(t, one(t, "a.sh", split).Text, "+ordinary 3")
}
