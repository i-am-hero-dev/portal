// Package gtd — tag_values.go counts the values of key:value tags (HERO-23):
// "person:sasha", "person:ivan" under "person". The contexts page lists them
// so "what to discuss with Sasha" is one click: /all?tag=person:sasha.
package gtd

import (
	"sort"
	"strings"

	taskmodel "iamhero.dev/internal/task/model"
)

// ValueCount is one value of a tag key and its open tasks.
type ValueCount struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	// Open counts open tasks with this key:value; Available those of them
	// that can be done now.
	Open      int `json:"open"`
	Available int `json:"available"`
}

// Ref is the filter form "key:value".
func (v ValueCount) Ref() string { return v.Key + ":" + v.Value }

// TagValues returns the values used per tag key on open tasks, most open
// tasks first. Values differing only in case count as one, matching the
// case-insensitive filter; the shown spelling is the smallest one, so it
// does not depend on map order.
func (idx *Index) TagValues() map[string][]ValueCount {
	type slot struct{ i int }
	byKey := map[string][]ValueCount{}
	seen := map[string]slot{}
	for _, t := range idx.byID {
		if taskmodel.IsClosed(t.Status) {
			continue
		}
		avail := idx.Available(t)
		counted := map[string]bool{}
		for _, tg := range t.Tags {
			if tg.Value == "" {
				continue
			}
			id := tg.Key + "\x00" + strings.ToLower(tg.Value)
			if counted[id] {
				continue
			}
			counted[id] = true
			s, ok := seen[id]
			if !ok {
				byKey[tg.Key] = append(byKey[tg.Key], ValueCount{Key: tg.Key, Value: tg.Value})
				s = slot{len(byKey[tg.Key]) - 1}
				seen[id] = s
			}
			if tg.Value < byKey[tg.Key][s.i].Value {
				byKey[tg.Key][s.i].Value = tg.Value
			}
			byKey[tg.Key][s.i].Open++
			if avail {
				byKey[tg.Key][s.i].Available++
			}
		}
	}
	for k := range byKey {
		vs := byKey[k]
		sort.SliceStable(vs, func(i, j int) bool {
			if vs[i].Open != vs[j].Open {
				return vs[i].Open > vs[j].Open
			}
			return strings.ToLower(vs[i].Value) < strings.ToLower(vs[j].Value)
		})
	}
	return byKey
}
