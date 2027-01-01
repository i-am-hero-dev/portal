package codelimits

import (
	"go/ast"
	"go/token"
	"slices"
	"strconv"
	"strings"
)

// valued are the flags of docker itself whose value is the next argument.
var valued = []string{"-H", "--host", "-c", "--context", "--config", "-l", "--log-level", "--tlscacert", "--tlscert", "--tlskey"}

// startsContainer is `docker run`: a test that calls a helper with it starts a server. Other
// Docker commands of an ordinary file are what the product does.
func (f *source) startsContainer(call *ast.CallExpr) bool {
	if !f.runsDocker(call) {
		return false
	}
	args := call.Args
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "CommandContext" && len(args) > 0 {
		args = args[1:]
	}
	if len(args) == 0 || written(args[0]) != "docker" {
		return false
	}
	words := make([]string, 0, 2) // the command, and what follows it
	for i := 1; i < len(args) && len(words) < 2; i++ {
		switch word := written(args[i]); {
		case len(words) == 0 && slices.Contains(valued, word):
			i++
		case len(words) == 0 && strings.HasPrefix(word, "-"):
		default:
			words = append(words, word)
		}
	}
	return len(words) > 0 && words[0] == "run" || slices.Equal(words, []string{"container", "run"})
}

// written is the value of a string in the code, "" for anything else.
func written(e ast.Expr) string {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return ""
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return ""
	}
	return s
}
