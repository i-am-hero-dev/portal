//go:build night

package runnercli

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/proto"
)

func TestReviewTrees_AnIgnoredRepositoryStays(t *testing.T) {
	t.Parallel()
	f := newReviewTreesFixture(t)
	edited, clean := f.tree(proto.ReviewTreePrefix+endedReview), f.tree(proto.ReviewTreePrefix+endedReview+"-b")
	files := []string{f.ignoredRepo(edited), f.ignoredRepo(clean)}
	f.write(edited, "a.txt", "b\n")
	f.drop(t.Context(), f.list(t.Context()), []string{endedReview})
	for _, file := range files {
		assert.FileExists(t, file)
	}
	assert.Contains(t, f.told[edited], "git repository inside")
}
