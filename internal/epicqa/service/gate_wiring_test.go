package service_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A program that builds a task service without the gate closes epics over their findings.
func TestGate_EveryTaskServiceHasIt(t *testing.T) {
	built := 0
	for _, dir := range []string{"../../../cmd", "../.."} {
		require.NoError(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, call := range strings.Split(string(raw), "tasksvc.New(tasksvc.Config{")[1:] {
				built++
				config, _, _ := strings.Cut(call, "})\n")
				assert.Contains(t, config, "EpicGate:", path)
			}
			return nil
		}))
	}
	assert.Positive(t, built)
}
