// Package bytecache bounds immutable object bytes and shares concurrent misses.
package bytecache

import (
	"container/list"
	"context"
	"slices"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

type entry struct {
	key  string
	data []byte
}

type Cache struct {
	maxBytes int
	mu       sync.Mutex
	bytes    int
	items    map[string]*list.Element
	order    list.List
	loads    singleflight.Group
}

func New(maxBytes int) *Cache {
	return &Cache{maxBytes: maxBytes, items: make(map[string]*list.Element)}
}

// Read returns shared bytes. Callers must treat the slice as read-only.
// The first miss performs the load; callers
// may stop waiting without canceling a load other callers share.
func (c *Cache) Read(ctx context.Context, key string, load func(context.Context) ([]byte, error)) ([]byte, error) {
	if c == nil || key == "" {
		return load(ctx)
	}
	if data, ok := c.find(key); ok {
		return data, nil
	}
	result := c.loads.DoChan(key, func() (any, error) {
		if data, ok := c.find(key); ok {
			return data, nil
		}
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		data, err := load(loadCtx)
		if err == nil {
			c.store(key, data)
		}
		return data, err
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case out := <-result:
		if out.Err != nil {
			return nil, out.Err
		}
		return out.Val.([]byte), nil
	}
}

func (c *Cache) find(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.items[key]; e != nil {
		c.order.MoveToFront(e)
		return e.Value.(entry).data, true
	}
	return nil, false
}

func (c *Cache) store(key string, data []byte) {
	if len(data) == 0 || len(data) > c.maxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for c.bytes+len(data) > c.maxBytes {
		last := c.order.Back()
		old := last.Value.(entry)
		delete(c.items, old.key)
		c.bytes -= len(old.data)
		c.order.Remove(last)
	}
	c.items[key] = c.order.PushFront(entry{key: key, data: slices.Clone(data)})
	c.bytes += len(data)
}
