package event

import "github.com/redis/go-redis/v9"

// borrowedClient hands a shared Redis client to Watermill without handing
// over its lifetime. Watermill's publisher and subscriber close the client
// they are given, so closing one of them used to close the process's one
// Redis client under everything else: the hub's shutdown then failed to flush
// lastSeen ("client is closed") and the waiter closed the client twice. The
// owner of the client closes it, exactly once.
type borrowedClient struct {
	redis.UniversalClient
}

// Close does nothing: the client belongs to whoever created it.
func (borrowedClient) Close() error { return nil }
