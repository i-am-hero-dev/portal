// Package version provides build-time version information injected via ldflags.
package version

// Build-time variables injected via ldflags.
var (
	GitBranch = "unknown"
	GitCommit = "unknown"
	BuildDate = "unknown"
	// Source is the GitHub repo and full commit of the build, as
	// owner/name@sha in lower case; set for release builds of the server.
	Source = ""
	// CommitTime is the commit's time (RFC3339), set for runner releases:
	// a runner updates only to a release newer than its own commit.
	CommitTime = ""
)

// Info returns version information as a map.
func Info() map[string]string {
	return map[string]string{
		"gitBranch": GitBranch,
		"gitCommit": GitCommit,
		"buildDate": BuildDate,
	}
}
