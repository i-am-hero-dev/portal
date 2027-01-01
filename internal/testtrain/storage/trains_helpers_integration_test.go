//go:build integration

package storage_test

import (
	"context"

	"iamhero.dev/internal/testtrain"
)

func watched(context.Context, *testtrain.Train) error { return nil }

func ended(told *[]string) func(context.Context, *testtrain.Job) error {
	return func(_ context.Context, j *testtrain.Job) error { *told = append(*told, j.State); return nil }
}
