package runnercli

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A change larger than the hub keeps still has the rule and its list in the prompt, and a
// file resolved in a merge is named apart, also when the list above cuts it off and in
// the review of a fix, which quotes no resolved diff.
func TestReviewRange_PastTheLimits(t *testing.T) {
	r := &proto.Run{ReviewBase: "base1", ReviewCommit: "head1", ReviewFix: "what the task changed since", ReviewScope: proto.ReviewScope{Merges: []string{"merge1"}}}
	for i := range model.MaxReviewFiles + 1 {
		r.ReviewScope.Files = append(r.ReviewScope.Files, fmt.Sprintf("f%05d.go", i))
	}
	r.ReviewScope.Files = append(r.ReviewScope.Files, "z.txt")
	r.ReviewScope.Conflicts = []string{"z.txt"}
	require.False(t, model.ValidReviewFiles(r.ReviewScope.Files), "the hub keeps no list of it")
	require.Contains(t, rangeText(r), "What belongs to this task:", "the rule stays")
	files := rangeFiles(r)
	require.Contains(t, files, "and 1802 more, which git diff --name-only --no-renames base1...head1")
	require.Contains(t, files, "ask for approval):\n- z.txt\n")
	require.Contains(t, files, "git show --remerge-diff --name-only --no-renames --format= merge1")
}

func TestReviewRange_NotKnownIsToldToo(t *testing.T) {
	for want, files := range map[string][]string{`"reviewFiles":[]`: {}, `"reviewFiles":["a.go"]`: {"a.go"}} {
		body, err := json.Marshal(proto.Report{ReviewFiles: files})
		require.NoError(t, err)
		require.Contains(t, string(body), want)
	}
	body, err := json.Marshal(proto.Report{})
	require.NoError(t, err)
	require.NotContains(t, string(body), "reviewFiles", "a heartbeat says nothing about them")
}
