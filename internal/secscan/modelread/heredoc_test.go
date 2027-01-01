package modelread

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// shellTexts are lines of a shell script in which the text ends later than it seems to.
var shellTexts = map[string]string{
	"behind the word and a space":        "read -r password <<EOF\nEOF \n" + gone + "\nEOF",
	"behind the word and a tab":          "read -r password <<EOF\nEOF\t\n" + gone + "\nEOF",
	"behind a word behind spaces":        "read -r password <<-EOF\n EOF\n" + gone + "\nEOF",
	"behind a word behind tab and space": "read -r password <<-EOF\n\t EOF\n" + gone + "\n\tEOF",
	"behind a word behind a tab":         "read -r password <<EOF\n\tEOF\n" + gone + "\nEOF",
	"up to a small word":                 "read -r password << eof\n" + gone + "\neof",
	"up to a small word behind tabs":     "read -r password <<-\t eof\n" + gone + "\n\teof",
	"behind the word in capitals":        "read -r password << eof\nEOF\n" + gone + "\neof",
	"up to a word in quotes":             "read -r password << 'eof'\n" + gone + "\neof",
	"up to two words":                    "read -r password <<'END OF'\nEND\n" + gone + "\nEND OF",
	"up to two words in quotes":          "read -r password <<\"the end\"\nthe\n" + gone + "\nthe end",
	"up to a word with a space behind":   "read -r password <<'EOF '\nEOF\n" + gone + "\nEOF ",
	"up to a word with a dot":            "read -r password <<EOF.1\nEOF\n" + gone + "\nEOF.1",
	"up to a word in pieces":             "read -r password <<E\"O\"F\nE\n" + gone + "\nEOF",
	"up to a word with a sign escaped":   "read -r password <<E\\ F\nE\n" + gone + "\nE F",
	"up to a sign":                       "read -r password <<!\n" + gone + "\n!",
	"up to a number":                     "read -r password <<1\n" + gone + "\n1",
	"up to an empty line":                "read -r password <<''\n" + gone,
	"up to a word with a tilde":          "read -r password <<~EOF\nEOF\n" + gone + "\n~EOF",
	"without a space before":             "read -r password<<EOF\n" + gone + "\nEOF",
	"from another number":                "read -r password 0<<EOF\n" + gone + "\nEOF",
	"behind a semicolon":                 "read -r password;cat<<EOF\n" + gone + "\nEOF",
	"before the name":                    "cat <<EOF > password.txt\n" + gone + "\nEOF",
	"in the second text":                 "read -r password <<A 3<<B\nx\nA\n" + gone + "\nB",
	"in the second text, both quoted":    "read -r password <<'A' 3<<-\"B\"\nB\nA\n" + gone + "\n\tB",
	"in a command":                       "password=$(cat <<EOF\n" + gone + "\nEOF\n)",
	"in a command in quotes":             "password=\"$(cat <<EOF\na \"b\n" + gone + "\nEOF\n)\"",
	"in a command in old quotes":         "password=`cat <<EOF\na ` b\n" + gone + "\nEOF\n`",
	"behind a command in quotes":         "password=\"$(cat <<EOF\nx\nEOF\n)\n" + gone + "\"",
	"behind quotes that stay open":       "password=\"a\n\" cat <<EOF\n" + gone + "\nEOF",
	"behind two dashes":                  "run --password-stdin -- sh <<EOF\n" + gone + "\nEOF",
	"behind an address":                  "login --password-stdin //x <<EOF\n" + gone + "\nEOF",
	"in the next line":                   "read -r password \\\n<<EOF\n" + gone + "\nEOF",
	"in a function":                      "get_password() {\n  x\n  y\n  cat << eof\n}\n" + gone + "\neof\n}",
	"said by a function":                 "get_password() {\n  x\n  y\n  echo " + gone + "\n}",
	"behind a sum":                       "password_bits=$((1 << 2)) cat <<EOF\n" + gone + "\nEOF",
	"behind another end of the line":     "read -r password <<EOF\nEOF\r\n" + gone + "\nEOF",
	"with two signs at the end":          "read -r password <<EOF\r\nEOF\n" + gone + "\r\nEOF\r",
	"behind a joined line":               "cat <<EOF >password.txt\nprefix\\\nEOF\n" + gone + "\nEOF",
	"behind three backslashes":           "cat <<EOF >password.txt\nprefix\\\\\\\nEOF\n" + gone + "\nEOF",
	"behind two joined lines":            "cat <<EOF >password.txt\na\\\nb\\\nEOF\n" + gone + "\nEOF",
	"behind a joined line and tabs":      "cat <<-EOF >password.txt\nprefix\\\n\tEOF\n" + gone + "\nEOF",
	"behind a joined line, second":       "cat <<A 3<<B >password.txt\nA\nprefix\\\nB\n" + gone + "\nB",
	"behind a return in the command":     "cat <<EOF >password.txt\r\nEOF\r\n" + gone + "\nEOF",
	"behind a return and a space":        "read -r password <<EOF \r\nEOF\r\n" + gone + "\nEOF",
	"behind a return that is the word":   "read -r password << \r\n)\n" + gone + "\n\r",
	"behind a command that goes on":      "cat <<EOF >password.txt \\\nEOF\n" + gone + "\nEOF",
	"behind a quote that goes on":        "read -r password <<EOF \"a\nEOF\nb\"\n" + gone + "\nEOF",
	"behind a small quote that goes on":  "read -r password <<EOF 'a\nEOF\nb'\n" + gone + "\nEOF",
	"behind an inner command":            "read -r password <<EOF $(echo\nEOF\n)\n" + gone + "\nEOF",
	"behind the word and a bracket":      "read -r password <<EOF\nEOF)\n" + gone + "\nEOF",
	"behind a word whose quote goes on":  "cat >password.txt <<'EOF\nEOF\n'\n" + gone + "\nEOF\nEOF",
	"behind such a word in big quotes":   "cat >password.txt <<\"EOF\nEOF\n\"\n" + gone + "\nEOF\nEOF",
	"behind such a word, second":         "cat >password.txt <<A 3<<'B\nA\nB\n'\n" + gone + "\nA\nB\nB",
	"behind such a word and a return":    "cat >password.txt <<'EOF\r\nEOF\r\n'\n" + gone + "\nEOF",
	"up to a word and an escaped return": "cat >password.txt <<'EOF'\\\r\nEOF\\\r\nx\r\n" + gone + "\r\nEOF\r",
	"up to such a word without quotes":   "cat >password.txt << EOF\\\r\nEOF\\\r\nx\r\n" + gone + "\r\nEOF\r",
	"up to such a word, empty quotes":    "cat >password.txt << EOF''\\\r\nEOF\\\r\nx\r\n" + gone + "\r\nEOF\r",
	"behind a key that is joined":        "cat <<EOF >password.txt\n" + keyBegin + "\n" + keyEnd + "\\\nEOF\n" + gone + "\nEOF",
	"behind a key joined in its middle":  "cat <<EOF >password.txt\n" + keyBegin + "\\\nEOF\n" + keyEnd + "\n" + gone + "\nEOF",
	"behind the end of a key, joined":    "cat <<EOF >password.txt\n" + keyEnd + "\\\nEOF\n" + gone + "\nEOF",
	"in the line of a key":               "read -r password <<EOF # " + keyBegin + keyEnd + "\n" + gone + "\nEOF",
	"up to a word behind a dollar":       "cat >password.txt << $'EOF'\n$EOF\n" + gone + "\nEOF",
	"up to a word in it, big quotes":     "cat >password.txt <<$\"EOF\"\nEOF\n" + gone + "\n$EOF",
	"in a function behind a key":         "get_password() {\n  a\n  b\n  c\n  k='" + keyBegin + "\nMIIE\n" + keyEnd + "'\n  echo " + gone + "\n}",
	"in a function, a name in the key":   "get_password() {\n  a\n  b\n  c\n  k='" + keyBegin + "\npwd=\"\n\"" + keyEnd + "'\n  echo " + gone + "\n}",
	"deeper than the name, behind a key": "password:\n" + keyBegin + "\n" + keyEnd + "\n  " + gone,
	"in a list behind a key":             "password=(\n" + keyBegin + "\n" + keyEnd + ")\n" + gone + "\n)",
	"in a list behind a key and a sign":  "password=(\n'" + keyBegin + "\n) MIIE\n" + keyEnd + "'\n" + gone + "\n)",
	"in a list with a key in a text":     "password=(\n\"" + keyBegin + "\n" + keyEnd + "\")\n" + gone + "\n)",
	"behind a key with a name in it":     "password:\n# token: " + keyBegin + keyEnd + "\n  x\n  " + gone,
	"in the line behind a key":           "--password\n" + keyBegin + keyEnd + "\n" + gone,
	"in a list that a key opens":         "password=(\nx " + keyBegin + keyEnd + " (\n)\n" + gone + "\n)",
}

const keyBegin, keyEnd = "-----BEGIN PRIVATE KEY-----", "-----END PRIVATE KEY-----"

func diffOf(sign, text string) string {
	return "@@ -1,9 +1,9 @@\n" + sign + strings.ReplaceAll(text, "\n", "\n"+sign)
}

func TestParts_NoSecretIsLeftInAHeredoc(t *testing.T) {
	for name, text := range shellTexts {
		for _, sign := range []string{"+", "-", " "} {
			for _, file := range []string{"a.sh", "a.yml", "Dockerfile"} {
				shown := one(t, file, diffOf(sign, text)).Text
				assert.NotContains(t, shown, gone, name+" "+sign+" "+file)
				assert.NotContains(t, shown, "PRIVATE KEY", name+" "+sign+" "+file)
			}
		}
	}
	for _, file := range []string{"a.rb", "a.tf"} { // there a space behind the word does not end it either
		assert.NotContains(t, one(t, file, diffOf("+", "password = <<-EOT\n  EOT \n"+gone+"\n  EOT")).Text, gone, file)
	}
	// Go code, too, can hold a script in a text.
	assert.NotContains(t, one(t, "a.go", diffOf("+", "x := `read -r password <<-EOF\n  EOF\n"+gone+"\nEOF`")).Text, gone)
	assert.NotContains(t, one(t, "a.rb", diffOf("+", "password = <<'END OF'\nEND\n"+gone+"\nEND OF")).Text, gone)
	assert.NotContains(t, one(t, "a.rb", diffOf("+", "password = << 'EOF\nEOF\n'\n"+gone+"\nEOF")).Text, gone)
	assert.NotContains(t, one(t, "a.go", diffOf("+", "func password() string {\n\ta := 1\n\tb := 2\n\tc := 3\n\tk := `"+keyBegin+"\nMIIE\n"+keyEnd+"`\n\treturn \""+gone+"\" + k\n}")).Text, gone)
	assert.NotContains(t, one(t, "a.rb", diffOf("+", "password = <<'EOF\nEOF\n'\n"+gone+"\nEOF")).Text, gone)
}

// A file of code can hold a script in a text that began in an earlier line, and Ruby has a word in backticks. What the code
// does not say for sure hides the rest.
func TestParts_NoSecretIsLeftInAHeredocOfCode(t *testing.T) {
	for _, c := range []struct{ file, opener, end string }{
		{"a.rb", "password = <<`EOF`", "EOF"},
		{"a.rb", "password = <<~`EOF`", "  EOF"},
		{"a.rb", "password = <<`EOF\nEOF\n`", "EOF"},
		{"a.go", "cat >password.txt <<$'EOF'", "EOF`"},
		{"a.go", "cat >password.txt << $\"EOF\"\n$EOF", "EOF`"},
		{"a.go", "cat >password.txt <<'1'", "1\n`"},
		{"a.go", "cat >password.txt <<' EOF'\nEOF", " EOF\n`"},
		{"a.go", "cat >password.txt <<''", "\n`"},
		{"a.go", "cat >password.txt << 'EO'F\nEO", "EOF\n`"},
		{"a.go", "cat >password.txt <<E\"O\"F\nE", "EOF\n`"},
		{"a.py", "cat >password.txt <<EOF.1\nEOF", "EOF.1\n\"\"\""},
		{"a.py", "cat >password.txt <<E\\ F\nE", "E F\n\"\"\""},
		{"a.go", "cat >password.txt <<'EOF' # c\r\nEOF\r", "EOF\n`"},
		{"a.py", "cat >password.txt << 'EOF' // c\r\nEOF\r", "EOF\n\"\"\""},
		{"a.js", "cat >password.txt <<EOF # c\r\nEOF\r", "EOF\n`"},
		{"a.rb", "cat >password.txt <<'EOF' # c\r\nEOF\r", "EOF"},
		{"a.rb", "cat <<'EOF' >password.txt\r\nEOF\r", "EOF"},
		{"a.py", "cat >password.txt <<A <<$'B'\nx\nA\n$B", "B\n\"\"\""},
	} {
		for _, sign := range []string{"+", "-", " "} {
			text := one(t, c.file, diffOf(sign, c.opener+"\n"+gone+"\n"+c.end)).Text
			assert.NotContains(t, text, gone, sign+c.opener)
		}
	}
}

// A heredoc that is over does not take the rest of the file with it.
func TestParts_ShowsWhatStandsBehindAHeredoc(t *testing.T) {
	for _, c := range []struct{ file, text string }{
		{"a.sh", "read -r password <<EOF\nx\nEOF"},
		{"a.sh", "read -r password <<-EOF\nx\n\t\tEOF"},
		{"a.sh", "read -r password << eof\nx\neof"},
		{"a.sh", "read -r password <<'END OF'\nx\nEND OF"},
		{"a.sh", "read -r password <<A 3<<B\nx\nA\ny\nB"},
		{"a.sh", "read -r password <<EOF\r\nx\r\nEOF\r"},
		{"a.sh", "password=\"$(cat <<EOF\nit's \"x\nEOF\n)\""},
		{"a.sh", "read -r password <<EOF\nx\\\\\nEOF"},
		{"a.sh", "read -r password <<'EOF'\nx\\\nEOF"},
		{"a.sh", "read -r password <<EOF\r\nx\\\r\nEOF\r"},
		{"a.sh", "read -r password <<EOF > \"$x\" # it's\nx\nEOF"},
		{"a.rb", "password = <<~EOT\r\n  a\r\n  EOT\r"},
		{"a.sh", "read -r password <<'EOF'\\\r\nx\r\nEOF\r\ny\r"},
		{"a.go", "read -r password <<'EOF' # c\r\nx\r\nEOF"},
		{"a.sh", "read -r password <<EOF\nx\\\n\nEOF"},
		{"a.sh", "password_bits=$((1 << 5))"},
		{"a.sh", "echo \"password <<EOF\""},
		{"a.sh", "x=1 # password <<EOF"},
		{"a.sh", "password=x # as <<EOF"},
		{"a.yml", "<<: *token"},
		{"a.yml", "- <<: *token"},
		{"a.yml", "<<<<<<< token"},
		{"a.tf", "password = <<-EOT\n  a\n  EOT"},
		{"a.rb", "password = <<~EOT\n  a\n  EOT"},
		{"a.rb", "tokens << token"},
		{"a.rb", "password = <<~EOT.strip\n  a\n  EOT"},
		{"a.go", "read -r password << 'EOT'\na\nEOT"},
		{"a.go", "token := 1 << n"},
		{"a.cpp", "std::cout << token << end;"},
	} {
		n := strings.Count(c.text, "\n") + 2
		text := one(t, c.file, diffOf("+", c.text+"\nordinary 1")).Text
		assert.True(t, strings.HasSuffix(text, "\n"+strconv.Itoa(n)+" +ordinary 1"), c.text+"\n"+text)
	}
}

// What is hidden because nobody knows where a text ends stays in its side and its piece.
func TestParts_AnUncertainEndHidesOnlyItsSideAndPiece(t *testing.T) {
	for _, name := range []string{"behind a word whose quote goes on", "behind a key that is joined"} {
		for sign, other := range map[string]string{"+": "-", "-": "+"} {
			patch := diffOf(sign, shellTexts[name]) + "\n" + other + "ordinary 1\n shared 2\n@@ -20,2 +20,2 @@\n" + sign + "ordinary 3\n ordinary 4"
			text := one(t, "a.sh", patch).Text
			assert.Contains(t, text, other+"ordinary 1", name)
			assert.NotContains(t, text, gone, name)
			if name == "behind a word whose quote goes on" { // the text of the other one is over
				assert.NotContains(t, text, "shared 2", name)
			}
			assert.Contains(t, text, sign+"ordinary 3", name)
			assert.Contains(t, text, " ordinary 4", name)
		}
	}
	after := one(t, "a.yml", diffOf("+", "x: "+keyBegin+"\n"+keyEnd+"\nordinary 5")).Text
	assert.Contains(t, after, "ordinary 5", "a key alone opens nothing")
}
