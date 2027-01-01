package mergeclose_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/mergeclose"
)

// The count is the read that the next one confirmed, dated between the two.
func TestCount(t *testing.T) {
	for name, tc := range map[string]struct {
		reads []string
		want  string
		at    int
	}{
		"the same at once":   {[]string{"a", "a"}, "a", 1},
		"a change, then not": {[]string{"a", "b", "b"}, "b", 2},
		"it goes back":       {[]string{"a", "b", "a", "a"}, "a", 3},
		"never the same":     {[]string{"a", "b", "c", "d"}, "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			reads, instants := 0, 0
			got, err := mergeclose.Count(t.Context(), func(context.Context) (mergeclose.Census, error) {
				reads++
				return mergeclose.Census{Read: tc.reads[reads-1]}, nil
			}, func() time.Time { instants++; return time.Unix(int64(instants), 0) }, 3)

			if tc.want == "" {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.Read)
			assert.Equal(t, time.Unix(int64(tc.at), 0), got.At)
		})
	}
}

func TestCount_AReadThatFails(t *testing.T) {
	down := errors.New("down")
	for fail := 1; fail <= 2; fail++ {
		reads := 0
		_, err := mergeclose.Count(t.Context(), func(context.Context) (mergeclose.Census, error) {
			if reads++; reads == fail {
				return mergeclose.Census{}, down
			}
			return mergeclose.Census{}, nil
		}, time.Now, 3)
		require.ErrorIs(t, err, down)
	}
}
