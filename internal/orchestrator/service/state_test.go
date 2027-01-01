package service

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The rules and the store count the same way, so what follows the rules is kept whole.
func TestStateOf_KeepsWhatTheRulesAllow(t *testing.T) {
	assert.Contains(t, rules, "at most "+strconv.Itoa(maxState)+" characters")
	for _, letter := range []string{"a", "ї", "漢", "🚚"} {
		whole := strings.Repeat(letter, maxState-5) + " next"
		assert.Equal(t, whole, stateOf("Done. <state>\n"+whole+"\n</state>"))
		assert.Equal(t, strings.Repeat(letter, maxState), stateOf("<state>"+strings.Repeat(letter, maxState+1)+"</state>"))
	}
	assert.Empty(t, stateOf("no state"))
}
