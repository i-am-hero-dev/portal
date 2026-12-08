package devicelogin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// Redis keys (all expire with the request):
//
//	devlogin:req:<lookupID>   the Request as JSON
//	devlogin:dev:<deviceHash> -> lookupID   (the new browser finds its request)
//	devlogin:code:<userCode>  -> lookupID   (typing the code on the other device)
const (
	keyReq  = "devlogin:req:"
	keyDev  = "devlogin:dev:"
	keyCode = "devlogin:code:"
)

// Store keeps requests in Redis.
type Store struct {
	rdb *redis.Client
}

// NewStore creates a store on rdb.
func NewStore(rdb *redis.Client) *Store { return &Store{rdb: rdb} }

// Create saves a request with the given ttl. It fails (false) when the user
// code is already taken by a live request, so the caller can draw another.
func (s *Store) Create(ctx context.Context, r *Request, ttl time.Duration) (bool, error) {
	raw, err := json.Marshal(r)
	if err != nil {
		return false, fmt.Errorf("marshal request: %w", err)
	}
	// SetNX on the code first: it is the only key that can collide.
	ok, err := s.rdb.SetNX(ctx, keyCode+r.UserCode, r.LookupID, ttl).Result() //nolint:staticcheck // atomic claim of the user code
	if err != nil || !ok {
		return false, err
	}
	pipe := s.rdb.TxPipeline()
	pipe.Set(ctx, keyReq+r.LookupID, raw, ttl)
	pipe.Set(ctx, keyDev+r.DeviceHash, r.LookupID, ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, fmt.Errorf("save request: %w", err)
	}
	return true, nil
}

// Get loads a request by lookup id.
func (s *Store) Get(ctx context.Context, lookupID string) (*Request, error) {
	raw, err := s.rdb.Get(ctx, keyReq+lookupID).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get request: %w", err)
	}
	return decode(raw)
}

// LookupByCode returns the lookup id behind a user code.
func (s *Store) LookupByCode(ctx context.Context, userCode string) (string, error) {
	id, err := s.rdb.Get(ctx, keyCode+userCode).Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("lookup code: %w", err)
	}
	return id, nil
}

// LookupByDevice returns the lookup id behind a device hash.
func (s *Store) LookupByDevice(ctx context.Context, deviceHash string) (string, error) {
	id, err := s.rdb.Get(ctx, keyDev+deviceHash).Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("lookup device: %w", err)
	}
	return id, nil
}

// Decide moves a pending request to its final state in one transaction
// (WATCH): of two people deciding at the same moment exactly one wins, the
// other gets ErrNotFound. The user-code key is dropped, so the code cannot
// be typed again; the request itself stays (keeping its remaining ttl) until
// the new browser collects it with Take.
func (s *Store) Decide(ctx context.Context, lookupID string, apply func(*Request)) (*Request, error) {
	key := keyReq + lookupID
	var decided *Request
	for range 3 {
		err := s.rdb.Watch(ctx, func(tx *redis.Tx) error {
			raw, err := tx.Get(ctx, key).Bytes()
			if errors.Is(err, redis.Nil) {
				return ErrNotFound
			}
			if err != nil {
				return fmt.Errorf("get request: %w", err)
			}
			r, err := decode(raw)
			if err != nil {
				return err
			}
			if r.Status != StatusPending {
				return ErrNotFound // already decided
			}
			apply(r)
			out, err := json.Marshal(r)
			if err != nil {
				return fmt.Errorf("marshal request: %w", err)
			}
			_, err = tx.TxPipelined(ctx, func(p redis.Pipeliner) error {
				p.SetArgs(ctx, key, out, redis.SetArgs{KeepTTL: true})
				p.Del(ctx, keyCode+r.UserCode)
				return nil
			})
			decided = r
			return err
		}, key)
		if errors.Is(err, redis.TxFailedErr) {
			continue // somebody else touched the key; look again
		}
		return decided, err
	}
	return nil, ErrNotFound
}

// Take is what the new browser's poll calls with its device hash. It returns
// the request in its current state; a decided request is removed here, so
// the result can be collected exactly once (GETDEL decides a race).
func (s *Store) Take(ctx context.Context, deviceHash string) (*Request, error) {
	lookupID, err := s.LookupByDevice(ctx, deviceHash)
	if err != nil {
		return nil, err
	}
	r, err := s.Get(ctx, lookupID)
	if err != nil {
		return nil, err
	}
	if r.Status == StatusPending {
		return r, nil
	}
	raw, err := s.rdb.GetDel(ctx, keyReq+lookupID).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, ErrNotFound // a concurrent poll collected it first
	}
	if err != nil {
		return nil, fmt.Errorf("take request: %w", err)
	}
	if err := s.rdb.Del(ctx, keyDev+deviceHash, keyCode+r.UserCode).Err(); err != nil {
		return nil, fmt.Errorf("clean request keys: %w", err)
	}
	return decode(raw)
}

// Cancel deletes a request (the new browser pressed "cancel").
func (s *Store) Cancel(ctx context.Context, deviceHash string) error {
	lookupID, err := s.LookupByDevice(ctx, deviceHash)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	r, err := s.Get(ctx, lookupID)
	if err != nil {
		return nil //nolint:nilerr // already gone is the goal
	}
	return s.rdb.Del(ctx, keyReq+lookupID, keyDev+deviceHash, keyCode+r.UserCode).Err()
}

func decode(raw []byte) (*Request, error) {
	var r Request
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("decode request: %w", err)
	}
	return &r, nil
}
