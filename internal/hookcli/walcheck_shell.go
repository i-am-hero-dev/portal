package hookcli

import (
	"path"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// maxShellDepth bounds `sh -c` inside `sh -c`.
const maxShellDepth = 3

var (
	shells = []string{"sh", "bash", "zsh"}
	// wrappers run the command that follows their own arguments.
	wrappers = map[string]wrapper{
		"command": {}, "exec": {}, "nohup": {}, "setsid": {}, "time": {},
		"sudo": {valueFlags: "ugh"}, "env": {valueFlags: "uC"}, "nice": {valueFlags: "n"}, "caffeinate": {valueFlags: "tw"},
		"timeout": {valueFlags: "ks", operands: 1}, "gtimeout": {valueFlags: "ks", operands: 1},
		"flock": {valueFlags: "wE", operands: 1}, "lockf": {valueFlags: "t", operands: 1},
	}
)

// wrapper says what stands between a wrapper's name and the command it runs:
// the short flags that take a value, and the operands (a duration, a lock file).
type wrapper struct {
	valueFlags string
	operands   int
}

// command returns args from the wrapped command on.
func (w wrapper) command(args []string) []string {
	operands := w.operands
	for len(args) > 0 {
		a := args[0]
		switch {
		case len(a) == 2 && a[0] == '-' && strings.Contains(w.valueFlags, a[1:]) && len(args) > 1:
			args = args[2:]
			continue
		case strings.HasPrefix(a, "-") || strings.Contains(a, "="):
		case operands > 0:
			operands--
		default:
			return args
		}
		args = args[1:]
	}
	return nil
}

// runsDeploy reports whether a shell command has a `make deploy` to run. The
// command is parsed, so the same words in an argument, a quoted text or a
// comment do not count, nor does a dry run. A heredoc counts only when the same
// command runs it as a script. Whether the deploy was reached is not known from
// the text: see bashCall.event.
func runsDeploy(command string) bool { return shellRuns(command, deployCall, 0) }

// runsPush is runsDeploy for `git push`.
func runsPush(command string) bool { return shellRuns(command, pushCall, 0) }

// runsMerge is runsDeploy for `gh pr merge`.
func runsMerge(command string) bool { return shellRuns(command, mergeCall, 0) }

func shellRuns(command string, want target, depth int) bool {
	if depth > maxShellDepth || !strings.Contains(command, want.word) { // most commands need no parsing
		return false
	}
	// The Bash tool runs the user's shell, so what is no Bash may be zsh.
	for _, lang := range []syntax.LangVariant{syntax.LangBash, syntax.LangZsh} {
		found, ok := scanShell(command, lang, want, depth)
		if found || ok {
			return found
		}
	}
	return false
}

// shellScan is the walk through one command. scripts holds the heredocs it
// wrote to files, by file name, for a later `bash that-file`.
type shellScan struct {
	want    target
	depth   int
	scripts map[string]string
}

// scanShell looks through the statements of command; ok is false when it could
// not be parsed to the end (the statements before the error were looked at).
func scanShell(command string, lang syntax.LangVariant, want target, depth int) (found, ok bool) {
	sc := shellScan{want: want, depth: depth, scripts: map[string]string{}}
	for stmt, err := range syntax.NewParser(syntax.Variant(lang)).StmtsSeq(strings.NewReader(command)) {
		if err != nil {
			return false, false
		}
		if sc.reaches(stmt) {
			return true, true
		}
		if exits(stmt) {
			break
		}
	}
	return false, true
}

// heredocRuns looks at `bash <<E`, and remembers `cat > file <<E`.
func (sc shellScan) heredocRuns(stmt *syntax.Stmt) bool {
	var body, file string
	for _, rd := range stmt.Redirs {
		switch {
		case rd.Hdoc != nil:
			body = words([]*syntax.Word{rd.Hdoc})[0]
		case rd.Word != nil && (rd.Op == syntax.RdrOut || rd.Op == syntax.AppOut):
			file = words([]*syntax.Word{rd.Word})[0]
		}
	}
	call, is := stmt.Cmd.(*syntax.CallExpr)
	if body == "" || !is || len(call.Args) == 0 {
		return false
	}
	args := words(call.Args)
	if slices.Contains(shells, path.Base(args[0])) && !slices.ContainsFunc(args[1:], func(a string) bool { return !strings.HasPrefix(a, "-") }) {
		return shellRuns(body, sc.want, sc.depth+1)
	}
	if file != "" {
		sc.scripts[file] += body
	}
	return false
}

// words returns the arguments as text; a part only the shell knows (a
// variable, a substitution) is left out of its word.
func words(args []*syntax.Word) []string {
	out := make([]string, 0, len(args))
	for _, w := range args {
		var b strings.Builder
		for _, p := range w.Parts {
			switch p := p.(type) {
			case *syntax.Lit:
				b.WriteString(p.Value)
			case *syntax.SglQuoted:
				b.WriteString(p.Value)
			case *syntax.DblQuoted:
				for _, q := range p.Parts {
					if l, is := q.(*syntax.Lit); is {
						b.WriteString(l.Value)
					}
				}
			}
		}
		out = append(out, b.String())
	}
	return out
}

func (sc shellScan) callCounts(args []string) bool {
	for len(args) > 0 {
		if sc.runsScript(args[0]) {
			return true
		}
		name, rest := path.Base(args[0]), args[1:]
		switch {
		case sc.want.match(name, rest):
			return true
		case slices.Contains(shells, name):
			return sc.shellRunsArg(rest)
		case name == "eval":
			return shellRuns(strings.Join(rest, " "), sc.want, sc.depth+1)
		}
		w, is := wrappers[name]
		if !is {
			return false
		}
		args = w.command(rest)
	}
	return false
}

// runsScript looks into a file this command wrote before.
func (sc shellScan) runsScript(file string) bool {
	return sc.scripts[file] != "" && shellRuns(sc.scripts[file], sc.want, sc.depth+1)
}

// shellRunsArg looks into the script of `bash -c '…'` (also -lc, -ec) or
// `bash file`.
func (sc shellScan) shellRunsArg(args []string) bool {
	for i, a := range args {
		if !strings.HasPrefix(a, "-") {
			return sc.runsScript(a)
		}
		if !strings.HasPrefix(a, "--") && strings.Contains(a, "c") {
			return i+1 < len(args) && shellRuns(args[i+1], sc.want, sc.depth+1)
		}
	}
	return false
}
