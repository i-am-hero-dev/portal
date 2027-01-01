package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/testfiles"
)

func TestFieldsOf_OnlyAChangeOfTheModel(t *testing.T) {
	for name, tc := range map[string]struct {
		change  func(t *testing.T, dir string)
		touched bool
	}{
		"nothing": {change: func(*testing.T, string) {}},
		"a new file that git does not know": {touched: true, change: func(t *testing.T, dir string) {
			write(t, dir, "internal/task/model/comment.go", "package model\n")
		}},
		"a changed file among others": {touched: true, change: func(t *testing.T, dir string) {
			write(t, dir, "internal/alone/alone.go", "package alone\n\nconst V = 2\n")
			write(t, dir, "internal/task/model/task.go", "package model\n\nconst V = 2\n")
			commit(t, dir)
		}},
		"a removed file": {touched: true, change: func(t *testing.T, dir string) {
			require.NoError(t, os.Remove(filepath.Join(dir, "internal/task/model/task.go")))
		}},
		"folders beside it": {change: func(t *testing.T, dir string) {
			write(t, dir, "internal/task/models/task.go", "package models\n")
			write(t, dir, "internal/task/storage/task.go", "package storage\n")
			write(t, dir, "assets/app.js", "2\n")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := newRepo(t)
			write(t, dir, "internal/task/model/task.go", "package model\n")
			commit(t, dir)
			_, err := run(dir, "git", "switch", "-q", "-c", "work")
			require.NoError(t, err)
			tc.change(t, dir)

			got, err := fieldsOf(dir, "main")
			require.NoError(t, err)
			if tc.touched {
				assert.Equal(t, []string{"-run=" + fieldTests, "./internal/task/storage"}, got)
			} else {
				assert.Empty(t, got)
			}
		})
	}
}

// A renamed test would leave the pattern matching nothing, and that run passes.
func TestFieldsOf_TheNamedTestsExist(t *testing.T) {
	const folder = "../../internal/task/storage/"
	files := []string{
		folder + "comment_storage_test.go", folder + "comment_round_trip_integration_test.go",
		folder + "suite_test.go", folder + "task_round_trip_integration_test.go",
	}
	testfiles.Reads(t, files...)
	var text strings.Builder
	for _, f := range files {
		body, err := os.ReadFile(f) //nolint:gosec // files of this repository
		require.NoError(t, err)
		text.Write(body)
	}
	for _, want := range []string{
		"func TestCommentStorageSuite(", "func (s *CommentStorageSuite) TestReadsAndMove_EveryField(",
		"func TestTaskStorageSuite(", "func (s *TaskStorageSuite) TestFindSubtaskRows_EveryFieldOfARow(",
	} {
		assert.Contains(t, text.String(), want)
	}
}
