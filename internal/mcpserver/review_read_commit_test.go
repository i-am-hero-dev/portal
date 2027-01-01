package mcpserver

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadCommit(t *testing.T) {
	asked := strings.Repeat("ab12", 10)
	for name, tc := range map[string]struct {
		read, asked, why string
		must             bool
	}{
		"not said":                          {"", asked, "", false},
		"only spaces":                       {"  ", asked, "", false},
		"a hosted one does not say":         {"", asked, "say in sha", true},
		"a hosted one, only spaces":         {" ", asked, "say in sha", true},
		"a hosted one, of no commit":        {"", "", "", true},
		"the asked one":                     {asked, asked, "", false},
		"in upper case, with a line end":    {strings.ToUpper(asked) + "\n", asked, "", false},
		"the asked one in upper case":       {asked, strings.ToUpper(asked), "", false},
		"an old review with a short id":     {asked, asked[:8], "", false},
		"another one":                       {strings.Repeat("cd34", 10), asked, "asks for the commit " + asked, false},
		"another one with the same start":   {asked[:39] + "0", asked, "asks for the commit " + asked, false},
		"another one than the short id":     {strings.Repeat("cd34", 10), asked[:8], "asks for the commit " + asked[:8], false},
		"its first digits":                  {asked[:8], asked, "40 hex digits", false},
		"one digit too short":               {asked[:39], asked, "40 hex digits", false},
		"one digit too long":                {asked + "0", asked, "40 hex digits", false},
		"no hash":                           {"HEAD", asked, "40 hex digits", false},
		"no review of a commit is answered": {asked, "", "leave sha out", false},
	} {
		t.Run(name, func(t *testing.T) {
			err := readCommit("DEMO-1", tc.read, tc.asked, tc.must)
			if tc.why == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.why)
			assert.ErrorContains(t, err, "Nothing was stored")
		})
	}
}
