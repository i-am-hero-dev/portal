package joblog

import (
	"regexp"
	"slices"
	"strings"

	"iamhero.dev/internal/release/model"
)

var (
	goFail    = regexp.MustCompile(`^\s*--- FAIL: (\S+) \(`)
	goPlace   = regexp.MustCompile(`^\s+(\S+\.go:\d+): ?(.*)$`)
	goField   = regexp.MustCompile(`^\s+(Error|Messages):\s+(.*)$`)
	goEnds    = regexp.MustCompile(`^\s+(Test:\s|Diff:$)`)
	goPackage = regexp.MustCompile(`^FAIL\t(\S+)(.*)$`)
	goRunning = regexp.MustCompile(`^\t\t(\S+) \(`)
	goHeader  = regexp.MustCompile(`^# \S+`)
	goRun     = regexp.MustCompile(`^=== (?:RUN|CONT|NAME)\s+(\S+)$`)
	goOver    = regexp.MustCompile(`^\s*--- (?:PASS|SKIP): (\S+) \(`)
	goCompile = regexp.MustCompile(`^(?:vet: )?(\S+\.go:\d+:\d+): (.+)$`)
)

// How much is kept while a log is read; limited cuts it further.
const (
	maxKept     = 1000 // failures of a kind, and started tests
	maxMessages = 4    // of a test
	maxLines    = 12   // of an assertion
)

const (
	goPanic   = "panic: "
	goPassed  = "ok  \t"
	noName    = "a panic"
	notBuilt  = "build failed"
	notSetUp  = "setup failed"
	noFailure = "the package failed and names no test"
)

// goTests reads the output of go test, go vet and the compiler. A package prints its
// failing tests first and its own result after them.
type goTests struct {
	now      []*goTest // of the package whose result is still to come
	done     []*goTest
	cut      []*goTest // of steps that ended before the result of the package
	at       int       // the line that is read
	compile  []placed
	loose    []placed           // look like those of the compiler, but may be output of a test
	verbose  map[string]*goTest // with -v the messages of a test come before its result
	allOf    bool               // verbose has every started test, not only maxKept
	current  *goTest            // the one of verbose whose lines these are
	header   bool               // the lines after "# package" are of the compiler
	dropped  int                // failures beyond maxKept, each time the log names them
	lost     int                // those of the package whose result is still to come
	lookLike int                // those of loose
	unbuilt  int                // those of packages that do not build
	packages []placed           // that failed without a test
	inTest   bool               // the lines are of the last test in now
	running  bool               // the next line names the test that ran at a panic
}

func (g *goTests) line(l string) {
	g.at++
	if g.running {
		g.running = false
		if m := goRunning.FindStringSubmatch(l); m != nil {
			g.now[len(g.now)-1].name = m[1]
		}
		return
	}
	if m := goFail.FindStringSubmatch(l); m != nil {
		g.testFailed(m[1])
		return
	}
	if m := goRun.FindStringSubmatch(l); m != nil {
		if g.verbose == nil {
			g.verbose = map[string]*goTest{}
		}
		if g.verbose[m[1]] == nil && (g.allOf || len(g.verbose) < maxKept) {
			g.verbose[m[1]] = &goTest{name: m[1]}
		}
		g.current, g.inTest = g.verbose[m[1]], false
		return
	}
	if m := goOver.FindStringSubmatch(l); m != nil {
		delete(g.verbose, m[1])
		g.current, g.inTest = nil, false
		return
	}
	if m := goPackage.FindStringSubmatch(l); m != nil {
		g.packageFailed(m[1], m[2])
		return
	}
	switch {
	case strings.HasPrefix(l, goPassed):
		g.now, g.loose, g.inTest, g.header = nil, nil, false, false // what looked like a failure was output of a test
		g.verbose, g.current, g.lost, g.lookLike = nil, nil, 0, 0
	case strings.HasPrefix(l, goPanic):
		g.panicked(l)
	case strings.TrimSpace(l) == "running tests:" && len(g.now) > 0 && g.now[len(g.now)-1].name == noName:
		g.running = true
	case l != "" && l[0] != ' ' && l[0] != '\t':
		g.inTest = false
		g.compiler(l)
	case g.inTest:
		g.now[len(g.now)-1].line(l)
	case g.current != nil:
		g.current.line(l)
	}
}

// next ends a step: the result of a package in a later one says nothing about its tests.
func (g *goTests) next() {
	g.cut = append(g.cut, g.now...)
	g.now, g.inTest, g.running, g.header = nil, false, false, false
	g.verbose, g.current = nil, nil
	g.dropped, g.lost = g.dropped+g.lost, 0
}

// full: no more failing tests are kept.
func (g *goTests) full() bool { return len(g.now)+len(g.done)+len(g.cut) >= maxKept }

func (g *goTests) testFailed(name string) {
	t := g.verbose[name]
	if t == nil {
		t = &goTest{name: name}
	}
	t.at = g.at
	delete(g.verbose, name)
	g.current = nil
	if g.inTest = !g.full(); !g.inTest {
		g.lost++
		return
	}
	g.now = append(g.now, t)
}

// compiler keeps a line that has the form of an error of the compiler, go vet or a linter.
func (g *goTests) compiler(l string) {
	m := goCompile.FindStringSubmatch(l)
	if m == nil {
		g.header = goHeader.MatchString(l)
		return
	}
	f := placed{model.Failure{Test: m[1], Error: m[2]}, g.at}
	switch {
	case g.header && len(g.compile) < maxKept:
		g.compile = append(g.compile, f)
	case g.header:
		g.dropped++
	case len(g.loose) < maxKept:
		g.loose = append(g.loose, f)
	default:
		g.lookLike++
	}
}

// panicked gives the panic to the test that failed right before it without a word.
func (g *goTests) panicked(l string) {
	switch n := len(g.now); {
	case n > 0 && g.lost == 0 && (g.now[n-1].name == noName || g.now[n-1].wordless()):
		if last := g.now[n-1]; last.wordless() {
			last.plain = []string{l}
		}
	case g.full():
		g.lost = max(g.lost, 1) // it belongs to a test that was left out, if there is one
	default:
		g.now = append(g.now, &goTest{name: noName, plain: []string{l}, at: g.at})
	}
	g.inTest = false
}

func (g *goTests) packageFailed(pkg, how string) {
	if len(g.now) == 0 && g.lost == 0 {
		why := noFailure
		for _, s := range []string{notBuilt, notSetUp} {
			if strings.Contains(how, s) {
				why = s
			}
		}
		switch {
		case len(g.packages) < maxKept:
			g.packages = append(g.packages, placed{model.Failure{Test: pkg, Error: why}, g.at})
		case why == notBuilt:
			g.unbuilt++
		default:
			g.dropped++
		}
	}
	for _, t := range g.now {
		t.pkg = pkg
	}
	g.done, g.now, g.loose, g.inTest = append(g.done, g.now...), nil, nil, false
	g.dropped, g.lost, g.lookLike = g.dropped+g.lost, 0, 0
	g.verbose, g.current = nil, nil
}

// leftOut is how many failures are missing in failures because of the limits.
func (g *goTests) leftOut() int {
	n := g.dropped + g.lost + g.lookLike
	if len(g.compile) == 0 { // as for the packages that were kept
		n += g.unbuilt
	}
	return n
}

// failures leaves out a test that failed only because of its subtests, and one that
// another step repeats without its package and without another error.
func (g *goTests) failures() []placed {
	out := append(slices.Clone(g.compile), g.loose...)
	all, known := slices.Clone(g.done), distinct{}
	for _, t := range g.done {
		known.add(model.Failure{Test: t.name, Error: t.failure().Error})
	}
	for _, t := range slices.Concat(g.cut, g.now) { // the step ended before the result of the package
		if t.name != noName && known.add(model.Failure{Test: t.name, Error: t.failure().Error}) {
			all = append(all, t)
		}
	}
	below := newSubtests(all)
	for _, t := range all {
		if f := t.failure(); f.Error != "" || !below.of(t) {
			out = append(out, placed{f, t.at})
		}
	}
	for _, p := range g.packages {
		if p.Error != notBuilt || len(g.compile) == 0 {
			out = append(out, p)
		}
	}
	return out
}
