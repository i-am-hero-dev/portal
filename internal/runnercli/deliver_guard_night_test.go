//go:build night

package runnercli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Main changed CI and the task's branch merged it: that is not the task's
// change. What the task itself changes shows, also inside the merge.
func TestGuardedChanges_MergeOfMain(t *testing.T) {
	t.Parallel()
	const ci = ".github/workflows/ci.yml"
	for name, tt := range map[string]struct {
		ours  map[string]string          // committed on the branch before the merge
		merge func(e *copyEnv, d string) // done in the merge before it is committed
		want  []string
	}{
		"main's change of CI":         {ours: map[string]string{"work.txt": "1"}},
		"the branch's own change":     {ours: map[string]string{"CODEOWNERS": "* @alice"}, want: []string{"CODEOWNERS"}},
		"a conflict solved in CI":     {ours: map[string]string{ci: "ours"}, merge: func(e *copyEnv, d string) { stage(e.t, d, ci, "both") }, want: []string{ci}},
		"CI changed by the merge":     {ours: map[string]string{"work.txt": "1"}, merge: func(e *copyEnv, d string) { stage(e.t, d, ci, "evil") }, want: []string{ci}},
		"main's CI left out":          {ours: map[string]string{"work.txt": "1"}, merge: func(e *copyEnv, d string) { run(e.t, d, "rm", "-q", "-f", ci) }, want: []string{ci}},
		"a new workflow by the merge": {ours: map[string]string{"work.txt": "1"}, merge: func(e *copyEnv, d string) { stage(e.t, d, ".github/x.yml", "evil") }, want: []string{".github/x.yml"}},
		"a conflict solved elsewhere": {ours: map[string]string{"shared.txt": "ours"}, merge: func(e *copyEnv, d string) { stage(e.t, d, "shared.txt", "both") }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := gitRepo(t)
			e := &copyEnv{t: t}
			run(t, dir, "checkout", "-q", "-b", "hero/DEMO-1")
			for file, text := range tt.ours {
				e.writes(dir, file, text)
			}
			run(t, dir, "checkout", "-q", "main")
			e.writes(dir, ci, "main")
			e.writes(dir, "shared.txt", "main")
			run(t, dir, "checkout", "-q", "hero/DEMO-1")
			_, _ = Git(t.Context(), dir, "merge", "-q", "--no-commit", "--no-ff", "main") // some conflict
			if tt.merge != nil {
				tt.merge(e, dir)
			}
			e.writes(dir, "work.txt", "2")
			require.Len(t, strings.Fields(run(t, dir, "log", "-1", "--format=%P")), 2)
			hits, err := guardedChanges(t.Context(), dir, "refs/heads/main", "hero/DEMO-1")
			require.NoError(t, err)
			require.ElementsMatch(t, tt.want, hits.blocked)
		})
	}
}

func stage(t *testing.T, dir, file, text string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, file)), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(text), 0o600))
	run(t, dir, "add", "-A")
}
