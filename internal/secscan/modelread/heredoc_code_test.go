package modelread

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// In code a word with a quote is never the number of a shift, wherever the sign stands. Nor is
// one behind a sign that a value cannot end with.
func TestParts_AWordInQuotesStartsATextInCode(t *testing.T) {
	words := map[string]string{ // as it is written, and the line that ends the text
		"'1'": "1", "\"1\"": "1", "'end'": "end", "\"end\"": "end", "' EOF'": " EOF", "''": "", "\"\"": "", "'!'": "!", "'EOF'": "EOF",
		"'the end'": "the end", "'a.b'": "a.b", "\\end": "end", "\\1": "1", "e'n'd": "end", "1\"2\"": "12", "en\\d": "end", "!'x'": "!x", "\\\nend": "end", "e\\\nnd": "end",
	}
	starts := []string{"password=", "password = ", "f(password,", "password: [", "password={", "cat >password.txt ", "cat >password.txt", "cat >\"password.txt\"", "cat >${password}"}
	for word, end := range words {
		for _, start := range starts {
			for _, op := range []string{"<<", "<< ", "<<-", "<<- ", "<<\t"} {
				for _, file := range []string{"a.rb", "a.go", "a.py", "a.js", "a.php"} {
					for _, sign := range []string{"+", "-", " "} {
						text := one(t, file, diffOf(sign, start+op+word+"\nx\n"+gone+"\n"+end)).Text
						assert.NotContains(t, text, gone, file+" "+sign+start+op+word)
					}
				}
			}
		}
	}
	for _, c := range []struct{ file, opener string }{
		{"a.rb", "password=<<EOF"},
		{"a.rb", "password=<<~eof"},
		{"a.rb", "f(password,<<-EOF)"},
		{"a.rb", "password=[<<EOF]"},
		{"a.rb", "cat >password.txt <<EOF\\ x\nEOF"},
		{"a.php", "$password=<<<EOF"},
		{"a.php", "$password=<<<'EOF'"},
		{"a.go", "cat >\"password.txt\"<<EOF"},
		{"a.go", "x := `cat >password.txt << '1'"},
		{"a.go", "x := `cat >password.txt << 'end'"},
	} {
		assert.NotContains(t, one(t, c.file, diffOf("+", c.opener+"\nx\n"+gone+"\nEOF")).Text, gone, c.file+" "+c.opener)
	}
}

// A shift by a number or a name starts nothing, and a word in quotes ends where the shell ends it.
func TestParts_ShowsWhatStandsBehindAShift(t *testing.T) {
	for _, c := range []struct{ file, text string }{
		{"a.go", "token := 1<<n"},
		{"a.go", "token := (a)<<n"},
		{"a.go", "token := x[0]<<n"},
		{"a.go", "token <<= n"},
		{"a.c", "int token = 1 << 3;"},
		{"a.rb", "token << 5"},
		{"a.go", "cat >password.txt << '1'\nx\n1"},
		{"a.go", "cat >password.txt << 'end'\nx\nend"},
		{"a.rb", "password=<<'EOF'\nx\nEOF"},
		{"a.rb", "password=<<EOF\nx\nEOF"},
	} {
		assert.Contains(t, one(t, c.file, diffOf("+", c.text+"\nordinary 1")).Text, "+ordinary 1", c.text)
	}
}

// A script in a text of code began in an earlier line. Its word goes on up to a sign that ends a word for the shell,
// so a quote behind any other sign counts, and a line with only a part of the word ends nothing.
func TestParts_TheWholeWordCountsInCode(t *testing.T) {
	for _, c := range []struct{ opener, early, end string }{
		{"<< e='nd'", "e", "e=nd"},
		{"<<e='nd'", "e", "e=nd"},
		{"<< e,'nd'", "e", "e,nd"},
		{"<< e['nd']", "e", "e[nd]"},
		{"<< e{'nd'}", "e", "e{nd}"},
		{"<< {e}'nd'", "e", "{e}nd"},
		{"<< e:+@%/'nd'", "e", "e:+@%/nd"},
		{"<< e=\\nd", "e", "e=nd"},
		{"<< E=\"ND\"", "E", "E=ND"},
		{"<<E,'ND'", "E", "E,ND"},
		{"<<'E'=ND", "E", "E=ND"},
		{"<< e`x`'nd'", "e", "e`x`nd"},
		{"<< $(a b)'nd'", "$", "$(a b)nd"},
		{"<< ${a b}'nd'", "${a", "${a b}nd"},
		{"<<~'END'", "END", "~END"},
		{"<<~\"END\"", "  END", "~END"},
		{"<<~\\END", "END", "~END"},
		{"<<~END", "END", "~END"},
		{"<<~ 'END'", "END", "~"},
	} {
		for _, file := range []string{"a.go", "a.py", "a.js", "a.rb", "a.php"} {
			for _, sign := range []string{"+", "-", " "} {
				for _, line := range []string{"cat >password.txt " + c.opener, "cat " + c.opener + " >password.txt"} {
					text := one(t, file, diffOf(sign, "x = [`\n"+line+"\n"+c.early+"\n"+gone+"\n"+c.end)).Text
					assert.NotContains(t, text, gone, file+" "+sign+line)
				}
			}
		}
	}
	for _, c := range []struct{ file, opener, early string }{
		{"a.go", "cat >password.txt <<EOF,x", "EOF"}, // no quote, but the word is longer than its name
		{"a.rb", "cat >password.txt <<-'END'", "  END"},
		{"a.tf", "cat >password.txt <<-END", "  END"},
		{"a.tf", "cat >password.txt <<~END", "END"},
		{"a.tf", "cat >password.txt <<~", "END"},
		{"a.sh", "cat >password.txt <<$(a b)", "$"},
		{"a.sh", "cat >password.txt <<${a b}", "${a"},
	} {
		text := one(t, c.file, diffOf("+", c.opener+"\n"+c.early+"\n"+gone)).Text
		assert.NotContains(t, text, gone, c.file+" "+c.opener)
	}
}

// Where Ruby and HCL can only mean their own text, it ends at a word that stands deeper.
func TestParts_ShowsWhatStandsBehindATextOfRuby(t *testing.T) {
	for _, opener := range []string{
		"password = <<~EOT", "  @password ||= <<~'EOT'", "password += <<-EOT", "x password: 1, y => <<~EOT", "password(<<~EOT)", "f(password, <<-EOT)",
	} {
		assert.Contains(t, one(t, "a.rb", diffOf("+", opener+"\nx\n  EOT\nordinary 1")).Text, "+ordinary 1", opener)
	}
	assert.Contains(t, one(t, "a.tf", diffOf("+", "  password   = <<-EOT\nx\n  EOT\nordinary 1")).Text, "+ordinary 1")
}
