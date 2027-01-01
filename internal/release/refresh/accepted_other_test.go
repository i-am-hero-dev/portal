package refresh_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
)

// A question of DEMO-1 names a commit of DEMO-2, with code or only texts, and one
// without a task. A review of DEMO-1 sent it back too.
// Approve there is about that commit alone, so the earlier work of DEMO-1 stays held.
func TestMarks_ApproveOnThePageOfAnotherTask(t *testing.T) {
	for _, title := range []string{"feat: export (DEMO-2)", "docs: export (DEMO-2)", "chore: no task"} {
		t.Run(title, func(t *testing.T) {
			r, gh := released(back("DEMO-1", "a"), back("DEMO-2", "b"), back("DEMO-1", "b"))
			gh.add("a", "feat: import (DEMO-1)")
			gh.add("b", title)
			if strings.HasPrefix(title, "docs") {
				gh.files = map[string][]string{sha("b"): {"docs/export.md"}}
			}
			r.line = read(t, r, gh)

			_, err := newSite(t, r).svc.ApproveTask(owner(), project, sha("b"), "DEMO-1", true)
			require.ErrorIs(t, err, release.ErrOtherScope) // and nothing is stored
			s := newSite(t, r)
			var mark model.Mark
			s.marks.EXPECT().Add(mock.Anything, mock.Anything).Run(keep(&mark)).Return(nil).Once()
			st, err := s.svc.ApproveTask(owner(), project, sha("b"), "DEMO-1", false)
			require.NoError(t, err)
			assert.Equal(t, strings.HasPrefix(title, "docs"), st.Line.Commits[1].TextOnly)
			require.Len(t, st.Marks, 1)
			assert.Empty(t, st.Marks[0].TaskKey)
			assert.Equal(t, "approved on the page of DEMO-1", st.Marks[0].Reason)
			r.marks = []model.Mark{mark}
			a := offers(t, r, "")
			require.NotNil(t, a.Blocked)
			assert.Equal(t, sha("a"), a.Blocked.Commit.SHA)
			assert.Equal(t, release.ReasonBack, a.Blocked.Reason)
		})
	}
}
