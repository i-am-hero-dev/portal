package redismem_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/pkg/redismem"
	"iamhero.dev/pkg/redismem/mocks"
)

func info(used, limit any) string {
	return fmt.Sprintf("# Memory\r\nused_memory:%v\r\nused_memory_human:1.00M\r\nused_memory_rss:999999\r\nmaxmemory:%v\r\nmaxmemory_human:256.00M\r\nmaxmemory_policy:volatile-lru\r\n", used, limit)
}

func TestRead(t *testing.T) {
	for name, tc := range map[string]struct {
		info  string
		err   error
		state string
	}{
		"just above 80%":    {info(801, 1000), nil, redismem.High},
		"at 80%":            {info(800, 1000), nil, redismem.OK},
		"just below":        {info(799, 1000), nil, redismem.OK},
		"no limit":          {info(801, 0), nil, redismem.OK},
		"not a number":      {info("much", 1000), nil, redismem.Unknown},
		"negative limit":    {info(1, -1), nil, redismem.Unknown},
		"no maxmemory line": {"used_memory:1\r\nmaxmemory_human:1K\r\n", nil, redismem.Unknown},
		"INFO refused":      {"", errors.New("NOPERM"), redismem.Unknown},
	} {
		t.Run(name, func(t *testing.T) {
			c := mocks.NewClient(t)
			cmd := redis.NewStringCmd(context.Background())
			cmd.SetVal(tc.info)
			cmd.SetErr(tc.err)
			c.EXPECT().Info(mock.Anything, "memory").Return(cmd)
			got := redismem.Read(t.Context(), c)
			assert.Equal(t, tc.state, got.State)
			assert.Equal(t, tc.state == redismem.Unknown, got.Err != nil)
		})
	}
}

// A Redis that takes the command and never answers is not waited for.
func TestRead_DoesNotWaitForAStalledRedis(t *testing.T) {
	c, release := mocks.NewClient(t), make(chan struct{})
	t.Cleanup(func() { close(release) })
	c.EXPECT().Info(mock.Anything, "memory").RunAndReturn(func(context.Context, ...string) *redis.StringCmd {
		<-release // as a socket read that no context ends
		return redis.NewStringCmd(context.Background())
	})
	read := make(chan redismem.Reading, 1)
	go func() { read <- redismem.Read(t.Context(), c) }()
	select {
	case got := <-read:
		assert.Equal(t, redismem.Unknown, got.State)
		assert.ErrorIs(t, got.Err, context.DeadlineExceeded)
	case <-time.After(3 * time.Second):
		t.Fatal("Read still waits for INFO")
	}
}
