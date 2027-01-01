package runnercli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/proto"
)

func TestRangeFiles_TheOwnResolutionApart(t *testing.T) {
	r := &proto.Run{ReviewResolved: "+of both merges", ReviewScope: proto.ReviewScope{Files: []string{"a.go"}}}
	assert.NotContains(t, rangeFiles(r), "Resolved by the commit under review")

	r.ReviewOwnResolved = "+of this merge"

	_, own, ok := strings.Cut(rangeFiles(r), "Resolved by the commit under review itself:\n")
	assert.True(t, ok)
	assert.Equal(t, "+of this merge\n\n", own)
}
