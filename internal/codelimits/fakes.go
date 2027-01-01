package codelimits

import (
	"go/ast"
	"maps"
	"strings"
)

const (
	// fakeFile lists the test files that write a storage by hand in place of a mock.
	fakeFile  = "internal/codelimits/storage_fakes.txt"
	fakeCheck = "internal/codelimits/fakes.go"
)

// methods is a set of methods, each with its types: `Get(context.Context,string)(error)`.
type methods map[string]bool

func (m methods) has(all methods) bool {
	for one := range all {
		if !m[one] {
			return false
		}
	}
	return len(all) > 0
}

// ofStorage: one that only takes and returns basic types is no storage by its methods
// alone. A file store has a Delete(ctx, id) as well.
func (m methods) ofStorage(name string) bool {
	if strings.Contains(strings.ToLower(name), "stor") {
		return true
	}
	for one := range m {
		if strings.Contains(one, module) {
			return true
		}
	}
	return false
}

// declared is a type, with the types that it embeds by their keys.
type declared struct {
	file   *source // nil while only a method of it was read
	name   string
	node   ast.Node // the type, or the function that it is in
	own    methods
	embeds []string
	iface  bool
	odd    bool // it embeds something that is not of this repository
	alias  bool // another name for the one type that it embeds
}

// fakes are the types in tests outside of storage packages with all methods of a storage
// interface that a storage package implements. Read from the text: a struct with no name is unseen.
func fakes(files []*source) offenders {
	real, tests := map[string]*declared{}, map[string]*declared{}
	for _, f := range files {
		if f.test {
			f.declare(tests)
		} else {
			f.declare(real)
		}
	}
	storages := storageInterfaces(real)
	// A test type also has the methods of a real storage that it embeds, and an alias is the
	// type it names. Other ordinary types give nothing: one may embed a whole service.
	every := maps.Clone(tests)
	for key, t := range real {
		if t.alias || t.file != nil && !t.iface && inStorage(t.file.dir) {
			every[key] = t
		}
	}
	// An interface of a storage brings its methods through whatever embeds it.
	for key, want := range storages {
		every[key] = &declared{own: want, iface: true}
	}
	out := offenders{}
	for key, t := range tests {
		if t.file == nil || t.iface || t.alias || inStorage(t.file.dir) {
			continue
		}
		have, fake := all(key, every, nil), false
		for _, e := range t.embeds {
			fake = fake || storages[named(e, every)] != nil
		}
		for _, want := range storages {
			fake = fake || have.has(want)
		}
		if fake {
			out[t.file.rel] = append(out[t.file.rel], t.node)
		}
	}
	return out
}

func storageInterfaces(real map[string]*declared) map[string]methods {
	var stored []methods
	for key, t := range real {
		if t.file != nil && !t.iface && !t.alias && inStorage(t.file.dir) {
			stored = append(stored, all(key, real, nil))
		}
	}
	out := map[string]methods{}
	for key, t := range real {
		if !t.iface || t.odd {
			continue
		}
		want := all(key, real, nil)
		if !want.ofStorage(t.name) {
			continue
		}
		for _, have := range stored {
			if have.has(want) {
				out[key] = want
				break
			}
		}
	}
	return out
}

// named is the type that a key stands for, through its aliases.
func named(key string, types map[string]*declared) string {
	for range 8 {
		t := types[key]
		if t == nil || !t.alias || len(t.embeds) != 1 {
			break
		}
		key = t.embeds[0]
	}
	return key
}

// all are the methods of a type with those of what it embeds.
func all(key string, types map[string]*declared, seen []string) methods {
	out, t := methods{}, types[key]
	if t == nil || len(seen) > 8 {
		return out
	}
	maps.Copy(out, t.own)
	for _, e := range t.embeds {
		maps.Copy(out, all(e, types, append(seen, key)))
	}
	return out
}
