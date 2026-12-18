package runnercli

import "testing"

// validRepoName is the shared check: path steps never pass.
func TestValidRepoName_PathStepsAreRefused(t *testing.T) {
	for in, want := range map[string]bool{"acme/app": true, ".": false, "..": false, "../x": false, "x/..": false, "./x": false} {
		if got := validRepoName(in); got != want {
			t.Errorf("validRepoName(%q) = %v, want %v", in, got, want)
		}
	}
}
