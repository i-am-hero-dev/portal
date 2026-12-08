// Package version provides build-time version information injected via ldflags.
package version

// Build-time variables injected via ldflags.
var (
	GitBranch = "unknown"
	GitCommit = "unknown"
	BuildDate = "unknown"
)

// Info returns version information as a map.
func Info() map[string]string {
	return map[string]string{
		"gitBranch": GitBranch,
		"gitCommit": GitCommit,
		"buildDate": BuildDate,
	}
}
