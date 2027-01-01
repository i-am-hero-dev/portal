package main

import (
	"slices"
	"strings"
)

// A new field of a task or comment model fails the tests that fill every field. They are storage
// tests with the tag integration, which the run with -short leaves out, so they are named here.
const (
	modelFolder = "internal/task/model/"
	fieldTests  = "TestCommentStorageSuite/^TestReadsAndMove_EveryField$|TestTaskStorageSuite/^TestFindSubtaskRows_EveryFieldOfARow$"
)

// fieldsOf is what `go test` needs to run them when the change touches the model, else nothing.
func fieldsOf(dir, base string) ([]string, error) {
	files, err := changedFiles(dir, base)
	if err != nil || !slices.ContainsFunc(files, func(f string) bool { return strings.HasPrefix(f, modelFolder) }) {
		return nil, err
	}
	return []string{"-run=" + fieldTests, "./internal/task/storage"}, nil
}
