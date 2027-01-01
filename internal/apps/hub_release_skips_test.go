package apps

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
)

func TestRepoSkips_AFailedReadDoesNotStopTheMarker(t *testing.T) {
	read := func(context.Context, string) ([]string, error) { return nil, errors.New("database is away") }
	got := skipsOrWhyNot(read, zap.NewNop())(context.Background(), "acme/app")
	assert.Equal(t, []string{"could not read which projects have acme/app and did not take it"}, got)
}
