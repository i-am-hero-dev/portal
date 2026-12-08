package tests

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/joho/godotenv"
)

// LoadEnv loads environment variables from .env files.
// If path is empty, it tries to find .env.local first, then .env from project root.
// If needPanic is true, panics when no env file is found.
//
// Usage in tests:
//
//	func (s *MySuite) SetupSuite() {
//	    tests.LoadEnv("", true) // Loads .env.local or .env from project root
//	}
func LoadEnv(path string, needPanic bool) {
	if path != "" {
		// Explicit path provided - use it directly
		loadEnvFile(path, needPanic)
		return
	}

	// Find project root and try .env.local first, then .env
	root := findProjectRoot()
	envLocalPath := filepath.Join(root, ".env.local")
	envPath := filepath.Join(root, ".env")

	// Try .env.local first (for local development)
	if _, err := os.Stat(envLocalPath); err == nil {
		if err := godotenv.Load(envLocalPath); err == nil {
			return
		}
	}

	// Fall back to .env
	if _, err := os.Stat(envPath); err == nil {
		if err := godotenv.Load(envPath); err == nil {
			return
		}
	}

	// No env file found
	if needPanic {
		panic("not found env file (.env.local or .env) in project root: " + root)
	}
}

// loadEnvFile loads a specific env file.
func loadEnvFile(path string, needPanic bool) {
	if _, err := os.Stat(path); err == nil {
		if err := godotenv.Load(path); err != nil && needPanic {
			panic("failed to load env file: " + path)
		}
	} else if needPanic {
		panic("not found env file: " + path)
	}
}

// findProjectRoot finds the project root by looking for go.mod.
// Uses runtime.Caller to get the current file location and traverses up.
func findProjectRoot() string {
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		return "."
	}

	// Start from the directory containing this file
	dir := filepath.Dir(currentFile)

	// Traverse up looking for go.mod
	for i := 0; i < 10; i++ { // Max 10 levels up
		goModPath := filepath.Join(dir, "go.mod")
		if _, err := os.Stat(goModPath); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break // Reached filesystem root
		}
		dir = parent
	}

	// Fallback: return current directory
	return "."
}
