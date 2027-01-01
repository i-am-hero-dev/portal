//go:build integration

package storage

// SetBeforeCIPush lets the tests of package storage_test race another run between
// the replace and the append of UpsertCICheck.
func SetBeforeCIPush(f func()) { beforeCIPush = f }
