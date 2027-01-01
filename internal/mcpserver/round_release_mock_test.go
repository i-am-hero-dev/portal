package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/mcpserver"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/internal/task"
)

// releases puts the standing st of the project's main branch behind the tools.
func (r *rrRig) releases(st *release.State) func(*mcpserver.Server) {
	m := mcpmocks.NewReleases(r.t)
	m.EXPECT().Candidate(mock.Anything, r.project.ID).Return(st, nil).Maybe()
	return func(s *mcpserver.Server) { s.WithReleases(m) }
}

// rrLine is a main branch of two commits of WORK-1 after production: rrSHA, then rrOther.
func rrLine() *releasemodel.Line {
	return &releasemodel.Line{Head: rrOther, Total: 2, Commits: []releasemodel.Commit{
		{SHA: rrSHA, Keys: []string{"WORK-1"}, OnBranch: true},
		{SHA: rrOther, Keys: []string{"WORK-1"}, Parents: []string{rrSHA}, OnBranch: true},
	}}
}

// The task service refuses a verdict that already speaks for the commit unless the release
// waits for one more, so the tool tells it what the release and the line say.
func TestStartReview_TellsWhatTheReleaseSaysOfTheCommit(t *testing.T) {
	for name, tc := range map[string]struct {
		standing release.Standing
		reviewer string
		lacking  bool
		needed   bool
	}{
		"nothing waits":                       {release.Standing{}, "Codex", false, false},
		"its own review is missing":           {release.Standing{Unreviewed: []string{"WORK-1"}}, "Codex", true, false},
		"that of another task is missing":     {release.Standing{Unreviewed: []string{"DEMO-2"}}, "Codex", false, false},
		"no task, Codex is asked":             {release.Standing{Block: &release.Block{Reason: release.ReasonNoTask, Alone: true}}, "Codex", true, true},
		"no task, another model is asked":     {release.Standing{Block: &release.Block{Reason: release.ReasonNoTask, Alone: true}}, "Opus", false, true},
		"only the ok of Codex is of any use ": {release.Standing{Block: &release.Block{Reason: release.ReasonNoTask, Alone: true}}, "codex sub-agent", true, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			st := &release.State{Line: rrLine(), Standings: []release.Standing{tc.standing}}
			st.Standings[0].Commit = &releasemodel.Commit{SHA: rrSHA}
			var in *task.ReviewStartInput
			r.starts(&in)
			r.serve(r.releases(st)).must("start_review", rrStart(rrSHA, tc.reviewer, nil))
			assert.Equal(t, tc.reviewer != "Opus", in.ByCodex)

			lacking, err := in.Lacking(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tc.lacking, lacking)
			needed, after, err := in.CodexNeeded(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tc.needed, needed)
			assert.Zero(t, after)

			covered, err := in.Covers(t.Context(), rrOther)
			require.NoError(t, err)
			assert.True(t, covered, "a verdict at the later commit speaks for this one")
			covered, err = in.Covers(t.Context(), "cccccccccccccccccccccccccccccccccccccccc")
			require.NoError(t, err)
			assert.False(t, covered, "what is not known counts as no")
		})
	}
}

// The answer of release_candidate names the commits of which the deploy ships nothing.
func TestReleaseCandidate_NamesWhatTheDeployShipsNothingOf(t *testing.T) {
	r := newRoundRig(t)
	line := rrLine()
	line.Commits[0].TextOnly, line.Commits[1].NotInDeploy = true, "runner"
	r.serve(r.releases(&release.State{Line: line, Answer: release.Answer{Candidate: &line.Commits[1]}}))
	out := r.must("release_candidate", map[string]any{"project_key": "WORK"})
	assert.Contains(t, out, `"text_only":[{"sha":"`+rrSHA+`"`)
	assert.Contains(t, out, `"not_in_deploy":[{"sha":"`+rrOther+`","title":"","only":"runner"}]`)
}
