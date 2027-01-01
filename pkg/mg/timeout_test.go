package mg

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// A session gives an operation 1 s unless the caller or the DSN says otherwise.
func TestSession_Timeout(t *testing.T) {
	const plain, long = "mongodb://127.0.0.1:27017", "mongodb://127.0.0.1:27017/?timeoutMS=15000"
	tests := map[string]struct {
		ses  *Session
		want time.Duration
	}{
		"default":                    {NewSessionBuilder(plain, "db"), time.Second},
		"WithConnectTimeout":         {NewSessionBuilder(plain, "db").WithConnectTimeout(5 * time.Second), 5 * time.Second},
		"DSN":                        {NewSessionBuilder(long, "db"), 15 * time.Second},
		"DSN over the caller's":      {NewSessionBuilder(long, "db").WithConnectTimeout(5 * time.Second), 15 * time.Second},
		"0 in the DSN means default": {NewSessionBuilder(plain+"/?timeoutMS=0", "db"), time.Second},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, tc.ses.timeout(options.Client().ApplyURI(tc.ses.dsn).Timeout))
		})
	}
}

// Connect and the operations after it use that limit. Nobody listens on this
// port, so each takes all of it.
func TestSession_WaitsAsLongAsTheDSNSays(t *testing.T) {
	ses := NewSessionBuilder("mongodb://127.0.0.1:1/?timeoutMS=500", "db").WithConnectTimeout(10 * time.Millisecond)
	start := time.Now()
	require.ErrorIs(t, ses.Connect(context.Background()), ErrConnection)
	require.GreaterOrEqual(t, time.Since(start), 400*time.Millisecond, "Connect")

	start = time.Now()
	require.Error(t, ses.Collection("things").FindOne(context.Background(), bson.D{}).Err())
	require.GreaterOrEqual(t, time.Since(start), 400*time.Millisecond, "a later operation")
}
