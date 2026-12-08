package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReview_Normalize(t *testing.T) {
	ok := &Review{Verdict: ReviewOK, Summary: "  fine  "}
	require.NoError(t, ok.Normalize())
	require.Equal(t, "fine", ok.Summary)

	back := &Review{Verdict: ReviewBack, Summary: "x", Points: []ReviewPoint{{Severity: SeverityBlocker, Where: "a", What: "b", Fix: "c"}}, NotChecked: []string{" iPhone ", ""}}
	require.NoError(t, back.Normalize())
	require.Equal(t, []string{"iPhone"}, back.NotChecked)
	require.Contains(t, back.Markdown(), "1. [blocker] a: b → c")
	require.Contains(t, back.Markdown(), "Not checked:\n- iPhone")

	for name, r := range map[string]*Review{
		"verdict":        {Verdict: "maybe", Summary: "x"},
		"summary":        {Verdict: ReviewOK},
		"back no points": {Verdict: ReviewBack, Summary: "x"},
		"severity":       {Verdict: ReviewOK, Summary: "x", Points: []ReviewPoint{{Severity: "major", What: "y"}}},
		"no what":        {Verdict: ReviewOK, Summary: "x", Points: []ReviewPoint{{Severity: SeverityNit}}},
	} {
		require.Error(t, r.Normalize(), name)
	}
}
