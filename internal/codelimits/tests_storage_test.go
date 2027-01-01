package codelimits

import (
	"go/ast"
	"go/parser"
	"go/types"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A pointer in a struct reads the variable as it is now, parentheses change nothing and a
// constant of another file places an element. None of it takes away what counted without it.
func TestTests_APointerReadsTheCurrentClient(t *testing.T) {
	t.Parallel()
	const head = mongoHead + "c, _ := mongo.Connect(); var other *mongo.Client; " +
		"type site struct{ C *mongo.Client }; type outer struct{ Inner *site }; "
	counted := []string{"a/a_test.go has 1"}
	for name, c := range map[string]struct {
		setup, asked string
		want         []string
	}{
		"written late":         {"v := site{}; s := outer{Inner: &v}; v.C = c", "s.Inner.C", counted},
		"replaced, still read": {"v := site{}; v.C = c; s := outer{Inner: &v}; v.C = other", "s.Inner.C", counted},
		"replaced whole":       {"v := site{}; s := outer{Inner: &v}; v = site{C: c}", "s.Inner.C", counted},
		"through a variable":   {"v := site{}; v.C = c; p := &v; s := outer{Inner: p}", "s.Inner.C", counted},
		"assigned":             {"v := site{}; v.C = c; s := outer{}; s.Inner = &v", "s.Inner.C", counted},
		"a read in parens":     {"s := []*mongo.Client{nil}; s[0] = c", "(s)[0]", counted},
		"a write in parens":    {"s := []*mongo.Client{nil}; (s)[0] = c", "s[0]", counted},
		"a pointer in parens":  {"v := site{}; s := outer{Inner: &v}; v.C = c", "(s.Inner).C", counted},
		"after a list key":     {"s := []*mongo.Client{4: nil, first: nil, c, 6: nil}", "s[2]", counted},
		"after an unknown key": {"s := []*mongo.Client{4: nil, x.First: nil, c}", "s[6]", counted},
		"after a sum":          {"s := []*mongo.Client{4: nil, first + 0: nil, c}", "s[6]", counted},
		"cleared by a const":   {"s := []*mongo.Client{c}; a := s; s[zero] = nil; a[0] = c", "s[0]", counted},
		"cleared in parens":    {"s := []*mongo.Client{c}; a := s; (s)[0] = nil; a[0] = c", "s[0]", counted},
		"never a client":       {"s := []*mongo.Client{nil}; (s)[0] = other", "s[0]", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{
				"a/a_test.go": head + c.setup + "; " + c.asked + ".Ping(ctx, nil) }\n",
				"a/b_test.go": "package a\n\nconst first, zero = 1, 0\n",
			}
			said(t, tests(t, files), c.want)
		})
	}
}

// The indices of a list literal are worked out once, however often they are asked.
func TestFollower_ListIndicesAreWorkedOutOnce(t *testing.T) {
	t.Parallel()
	e, err := parser.ParseExpr("[]int{1, 2, 3}")
	require.NoError(t, err)
	lit, ok := e.(*ast.CompositeLit)
	require.True(t, ok)
	f := &follower{info: &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}}
	assert.Equal(t, "[0]", f.position(lit, 0))
	lit.Elts = nil // another walk of the elements would find none
	assert.Equal(t, "[2]", f.position(lit, 2))
}
