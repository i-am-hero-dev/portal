package components

import "iamhero.dev/pkg/version"

// assetURL appends the build commit to a static asset path so browsers
// fetch the new CSS/JS after every deploy instead of a cached old copy.
func assetURL(path string) string {
	return path + "?v=" + version.GitCommit
}

// StaticURL is assetURL for views in other packages (a page that loads its own
// script, e.g. the sign-in approval page's QR scanner).
func StaticURL(path string) string { return assetURL(path) }

// appVersion is the build in <meta name="app-version">; see apps/hub_version.go.
func appVersion() string { return version.GitCommit }
