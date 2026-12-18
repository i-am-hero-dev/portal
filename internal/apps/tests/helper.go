package tests

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// LoadJSONTestData loads a JSON file from the testdata directory
func LoadJSONTestData(t *testing.T, name string) (file io.Reader) {
	// open file
	file, err := os.Open(fmt.Sprintf("testdata/%s.json", name))
	require.NoError(t, err, "opening test data file should not return error")

	// read file
	body, err := io.ReadAll(file)
	require.NoError(t, err, "reading test data file should not return error")

	return bytes.NewReader(body)
}

func LoadJSONtoString(t *testing.T, name string) string {
	// open file
	file, err := os.Open(fmt.Sprintf("testdata/%s.json", name))
	require.NoError(t, err, "opening test data file should not return error")

	// read file
	body, err := io.ReadAll(file)
	require.NoError(t, err, "reading test data file should not return error")

	return string(body)
}

// LoadJSONTestDataWithPrefix loads a JSON file from the testdata directory with a prefix
func LoadJSONTestDataWithPrefix(t *testing.T, prefix string) (files map[string][]byte) {
	fileList, err := filepath.Glob(fmt.Sprintf("testdata/%s*.json", prefix))
	if err != nil {
		return nil
	}

	files = make(map[string][]byte)

	for _, fileName := range fileList {
		// open file
		file, err := os.Open(fileName)
		require.NoError(t, err, "opening test data file should not return error")

		// read file
		files[fileName], err = io.ReadAll(file)
		require.NoError(t, err, "reading test data file should not return error")
	}

	return files
}
