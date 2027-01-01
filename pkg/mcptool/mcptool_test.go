package mcptool

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsIamhero(t *testing.T) {
	cases := []struct {
		tool, short string
		want        bool
	}{
		{"mcp__iamhero__claim_task", "claim_task", true},
		{"mcp__plugin_iamhero_iamhero__claim_task", "claim_task", true},
		{"mcp__plugin_iamhero_iamhero__release_task", "release_task", true},
		{"mcp__plugin_iamhero_iamhero__claim_task", "release_task", false},
		{"mcp__other__claim_task", "claim_task", false},
		{"mcp__plugin_acme_iamhero__claim_task", "claim_task", false},
		{"claim_task", "claim_task", false},
		{"Bash", "claim_task", false},
		{"mcp__iamhero__claim_task_extra", "claim_task", false},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, IsIamhero(c.tool, c.short), c.tool+" / "+c.short)
	}
}
