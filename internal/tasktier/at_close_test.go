package tasktier

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestAtClose(t *testing.T) {
	closed := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return closed.Add(time.Duration(minutes) * time.Minute) }
	predicted := Change{Kind: KindPredicted, Names: []string{"fix"}, Version: "v1", At: at(-50)}
	pending := Change{Kind: KindActual, State: StatePending, Version: "v2", At: at(-40)}
	actual := Change{Kind: KindActual, State: StateComplete, Names: []string{"infra", "runtime"}, Version: "v2", At: at(-30)}
	owner := Change{Kind: KindOwner, Names: []string{"docs"}, Version: "v3", At: at(-20)}
	cleared := Change{Kind: KindOwner, Version: "v3", At: at(-10)}
	late := Change{Kind: KindOwner, Names: []string{"security"}, Version: "v4", At: at(5)}

	for name, c := range map[string]struct {
		history []Change
		names   []string
		version string
	}{
		"nothing":                  {nil, []string{}, ""},
		"predicted only":           {[]Change{predicted}, []string{"fix"}, "v1"},
		"diff not read":            {[]Change{predicted, pending}, []string{"fix"}, "v1"},
		"several from the diff":    {[]Change{predicted, pending, actual}, []string{"infra", "runtime"}, "v2"},
		"the owner's":              {[]Change{predicted, actual, owner}, []string{"docs"}, "v3"},
		"the owner's, taken back":  {[]Change{predicted, actual, owner, cleared}, []string{"infra", "runtime"}, "v2"},
		"changed after it closed":  {[]Change{predicted, actual, late}, []string{"infra", "runtime"}, "v2"},
		"only after it was closed": {[]Change{late}, []string{}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			names, version := AtClose(c.history, closed)
			assert.Equal(t, c.names, names)
			assert.Equal(t, c.version, version)
		})
	}
}

func TestEffective_InSet(t *testing.T) {
	assert.Nil(t, Effective{Names: []string{"fix"}}.InSet(), "no repo, no tier")
	assert.Equal(t, []string{"fix"}, Effective{Applies: true, Names: []string{"fix", "gone"}, NotInSet: []string{"gone"}}.InSet())
}
