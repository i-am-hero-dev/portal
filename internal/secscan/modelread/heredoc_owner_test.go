package modelread

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// ownerCase is a line of a script in a text of code that began in an earlier line: the line that
// the language takes for the end of the heredoc, and the one that ends it for the shell.
type ownerCase struct{ file, opener, early, end string }

var ownerCases = []ownerCase{
	{"a.go", "cat >password.txt << //e'nd'", "x", "//end"},
	{"a.js", "cat -- >password.txt <<'END'", "x", "END"},
	{"a.go", "cat //tmp/x >password.txt <<END", "x", "END"},
	{"a.go", "cat <<A //x >password.txt <<'B'", "A", "B"},
	{"a.go", "cat >password.txt <<END //t 'a", "END\nb'", "END"},
	{"a.go", "cat >password.txt <<END //t \\", "END", "END"},
	{"a.rb", "cat >'x(y' >password.txt <<~'END'", "END", "~END"},
	{"a.rb", "cat >\"`echo \"x(y\"`\" >password.txt <<-'END'", "  END", "END"},
	{"a.rb", "cat >'x(y' >password.txt <<-'END'", "  END", "END"},
	{"a.rb", "cat >\"x(y\" >password.txt <<-'END'", "  END", "END"},
	{"a.rb", "cat >'x\\' >\"x(y\" >password.txt <<-'END'", "  END", "END"},
	{"a.rb", "cat >${p#x(} >password.txt <<-'END'", "  END", "END"},
	{"a.tf", "cat >'x(y' >password.txt <<-END", "  END", "END"},
	{"a.rb", "x = %x(cat >password.txt <<-'END'", "  END", "END"},
	{"a.rb", "x = %q(cat >password.txt <<-'END'", "  END", "END"},
	{"a.rb", "x = %Q(cat >password.txt <<-END", "  END", "END"},
	{"a.rb", "f(%w(cat >password.txt <<~'END'", "END", "~END"},
}

func TestParts_HidesTheRestWhenAScriptMayReadTheHeredoc(t *testing.T) {
	for _, c := range ownerCases {
		for _, sign := range []string{"+", "-", " "} {
			body := "x = [`\n" + c.opener + "\n" + c.early + "\n" + gone + "\n" + c.end + "\nplain 1"
			text := one(t, c.file, diffOf(sign, body)).Text
			assert.NotContains(t, text, gone, c.file+" "+sign+c.opener)
			assert.NotContains(t, text, "plain 1", c.file+" "+sign+c.opener)
		}
	}
}

// These never look like a call: they end where the shell ends them, not at the deeper word.
func TestParts_ABracketThatIsNoCallEndsAsInTheShell(t *testing.T) {
	for _, c := range []ownerCase{
		{"a.rb", "cat >x\\(y >password.txt <<-'END'", "  END", "END"},
		{"a.rb", "cat >\"$(echo \"x(y\")\" >password.txt <<-'END'", "  END", "END"},
	} {
		body := "x = [`\n" + c.opener + "\n" + c.early + "\n" + gone + "\n" + c.end + "\nplain 1"
		text := one(t, c.file, diffOf("+", body)).Text
		assert.NotContains(t, text, gone, c.opener)
		assert.Contains(t, text, "plain 1", c.opener)
	}
}

// Only the side that has the heredoc is hidden, with the lines that both share, up to the next piece.
func TestParts_AHeredocOfAScriptHidesItsOwnSide(t *testing.T) {
	for _, c := range ownerCases {
		for sign, other := range map[string]string{"+": "-", "-": "+"} {
			patch := diffOf(sign, c.opener+"\n"+c.early) + "\n" + other + "ordinary 1\n shared 1\n" + sign + gone +
				"\n@@ -90,1 +90,1 @@\n ordinary 2"
			text := one(t, c.file, patch).Text
			assert.NotContains(t, text, gone, c.opener)
			assert.NotContains(t, text, "shared 1", c.opener)
			assert.Contains(t, text, other+"ordinary 1", c.opener)
			assert.Contains(t, text, "ordinary 2", c.opener)
		}
	}
}

func TestParts_ShowsWhatStandsBehindACallOrAComment(t *testing.T) {
	for _, c := range []struct{ file, text string }{
		{"a.rb", "f('a(b', password, <<~EOT)\nx\n  EOT"},
		{"a.rb", "f(\"a\\n\", password, <<-EOT)\nx\n  EOT"},
		{"a.rb", "$stdout.puts(password, <<~EOT)\nx\n  EOT"},
		{"a.rb", "password = 1 # cat <<'EOF'"},
		{"a.go", "token := f() # cat <<'EOF'"},
		{"a.go", "token := 1<<n // a shift"},
		{"a.go", "cat >password.txt <<'EOF' // note\nx\nEOF"},
	} {
		assert.Contains(t, one(t, c.file, diffOf("+", c.text+"\nordinary 1")).Text, "+ordinary 1", c.text)
	}
}
