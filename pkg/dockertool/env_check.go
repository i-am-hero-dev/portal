package dockertool

import (
	"os"
	"runtime"
)

// IsRunningInDockerContainer reports whether the process is running inside a Docker container.
func IsRunningInDockerContainer() bool {
	_, err := os.Stat("/.dockerenv")
	return err == nil
}

// IsDarwinOS reports whether the current OS is macOS.
func IsDarwinOS() bool {
	return runtime.GOOS == "darwin"
}
