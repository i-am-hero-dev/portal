// Package settingscheck stores short-lived outcomes for settings tests.
package settingscheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const retention = 30 * time.Minute
const lastRetention = 30 * 24 * time.Hour

var errResultsUnavailable = errors.New("settings test results are unavailable")

type Results struct{ Redis redis.UniversalClient }

// Save keeps the outcome of one test while its page may still ask for it.
func (r Results) Save(ctx context.Context, id string, value any) error {
	return r.store(ctx, id, value, retention)
}

// SaveLast keeps the newest outcome of a kind of test, shown on later visits.
func (r Results) SaveLast(ctx context.Context, id string, value any) error {
	return r.store(ctx, id, value, lastRetention)
}

func (r Results) store(ctx context.Context, id string, value any, ttl time.Duration) error {
	if r.Redis == nil {
		return errResultsUnavailable
	}
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode settings test result: %w", err)
	}
	if err = r.Redis.Set(ctx, "settings-test:"+id, data, ttl).Err(); err != nil {
		return fmt.Errorf("save settings test result: %w", err)
	}
	return nil
}

func (r Results) Load(ctx context.Context, id string, out any) (bool, error) {
	if r.Redis == nil {
		return false, errResultsUnavailable
	}
	data, err := r.Redis.Get(ctx, "settings-test:"+id).Bytes()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load settings test result: %w", err)
	}
	if err = json.Unmarshal(data, out); err != nil {
		return false, fmt.Errorf("decode settings test result: %w", err)
	}
	return true, nil
}
