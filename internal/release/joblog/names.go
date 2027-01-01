package joblog

import (
	"cmp"
	"hash/maphash"
	"io"
	"maps"
	"slices"
)

// Names lists what the log says failed, each test once and however often it failed, in the
// order of the log; browser tests come after those of the Go tools. No limit hides a test or,
// with -v, the error of one, however many are started and not finished.
func Names(r io.Reader) ([]string, error) {
	n := names{seed: maphash.MakeSeed()}
	l, err := readTaking(r, goTests{allOf: true}, n.take)
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	add := func(name string) {
		if name = short(name, maxTest); !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	named := map[mention]bool{} // before the name is joined: a test stands there for each error
	for _, t := range n.failed(&l.tests) {
		if m := (mention{pkg: t.pkg, name: t.name}); !named[m] {
			named[m] = true
			add(t.failure().Test)
		}
	}
	for _, f := range l.browser.failures() {
		add(f.Test)
	}
	return out, nil
}

// mention is a failure without its text: err is a hash of it, 0 for none.
type mention struct {
	pkg, name string
	err       uint64
}

// places has the first line of each mention.
type places map[mention]int

func (p *places) add(m mention, at int) {
	if *p == nil {
		*p = places{}
	}
	if was, ok := (*p)[m]; !ok || at < was {
		(*p)[m] = at
	}
}

// names takes the failures out of goTests as they come, so that its limits are never reached
// and a failure that is repeated is kept once.
type names struct {
	seed               maphash.Seed
	now, done, cut     places // of the lists with these names in goTests
	compile, loose     places
	unbuilt, otherwise places // packages that name no test
}

func (n *names) of(t *goTest) mention {
	m := mention{name: t.name}
	if !t.wordless() {
		m.err = maphash.String(n.seed, t.message())
	}
	return m
}

// take leaves the last test and the last loose error in g: more lines may belong to the test,
// and that g has none left tells that the package is over.
func (n *names) take(g *goTests) {
	switch {
	case len(g.done) > 0:
		for _, t := range g.done {
			n.now.add(n.of(t), t.at)
		}
		for m, at := range n.now {
			m.pkg = g.done[0].pkg
			n.done.add(m, at)
		}
		n.now, g.done = nil, nil
	case len(g.cut) > 0:
		n.end(g.cut)
		g.cut = nil
	case len(g.now) == 0:
		n.now = nil // of a package that passed
	case len(g.now) > 1:
		last := len(g.now) - 1
		for _, t := range g.now[:last] {
			n.now.add(n.of(t), t.at)
		}
		g.now = []*goTest{g.now[last]}
	}
	if last := len(g.loose) - 1; last < 0 {
		n.loose = nil
	} else if last > 0 {
		n.loose.addAll(g.loose[:last])
		g.loose = []placed{g.loose[last]}
	}
	n.compile.addAll(g.compile)
	for _, p := range g.packages {
		if p.Error == notBuilt {
			n.unbuilt.add(mention{name: p.Test}, p.at)
		} else {
			n.otherwise.add(mention{name: p.Test}, p.at)
		}
	}
	g.compile, g.packages = nil, nil
}

func (p *places) addAll(all []placed) {
	for _, f := range all {
		p.add(mention{name: f.Test}, f.at)
	}
}

// end is for tests whose step or log ended before the result of their package.
func (n *names) end(last []*goTest) {
	for _, t := range last {
		n.now.add(n.of(t), t.at)
	}
	for m, at := range n.now {
		n.cut.add(m, at)
	}
	n.now = nil
}

// failed is what goTests.failures leaves of a log, in the order of the log.
func (n *names) failed(g *goTests) []*goTest {
	n.end(g.now)
	n.loose.addAll(g.loose)
	known := map[mention]bool{}
	for m := range n.done {
		known[mention{name: m.name}], known[mention{name: m.name, err: m.err}] = true, true
	}
	all := maps.Clone(n.done)
	for m, at := range n.cut {
		if m.name != noName && !known[m] {
			all.add(m, at)
		}
	}
	var tests, out []*goTest
	for m := range all {
		tests = append(tests, &goTest{pkg: m.pkg, name: m.name})
	}
	below := newSubtests(tests)
	for m, at := range all {
		if t := (&goTest{pkg: m.pkg, name: m.name, at: at}); m.err != 0 || !below.of(t) {
			out = append(out, t)
		}
	}
	others := []places{n.compile, n.loose, n.otherwise}
	if len(n.compile) == 0 {
		others = append(others, n.unbuilt)
	}
	for _, p := range others {
		for m, at := range p {
			out = append(out, &goTest{name: m.name, at: at})
		}
	}
	slices.SortFunc(out, func(a, b *goTest) int { return cmp.Compare(a.at, b.at) })
	return out
}
