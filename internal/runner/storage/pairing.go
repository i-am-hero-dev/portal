package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/redis/go-redis/v9"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

// Redis keys, both expire with the pairing:
//
//	runnerpair:sec:<secretHash>  the Pairing as JSON
//	runnerpair:code:<code>       -> secretHash (the owner types the code)
const (
	keySecret = "runnerpair:sec:"
	keyCode   = "runnerpair:code:"
)

var _ runner.PairingStore = (*PairingStore)(nil)

// PairingStore implements runner.PairingStore on Redis.
type PairingStore struct {
	rdb *redis.Client
}

// NewPairingStore creates the store.
func NewPairingStore(rdb *redis.Client) *PairingStore { return &PairingStore{rdb: rdb} }

// Create saves p for model.PairingTTL. The code is claimed first with SETNX,
// because it is the only key that can collide.
func (s *PairingStore) Create(ctx context.Context, p *model.Pairing) (bool, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return false, fmt.Errorf("marshal pairing: %w", err)
	}
	ok, err := s.rdb.SetNX(ctx, keyCode+p.Code, p.SecretHash, model.PairingTTL).Result() //nolint:staticcheck // atomic claim of the code
	if err != nil || !ok {
		return false, err
	}
	if err := s.rdb.Set(ctx, keySecret+p.SecretHash, raw, model.PairingTTL).Err(); err != nil {
		return false, fmt.Errorf("save pairing: %w", err)
	}
	return true, nil
}

// BySecretHash loads a pairing by its secret hash.
func (s *PairingStore) BySecretHash(ctx context.Context, secretHash string) (*model.Pairing, error) {
	raw, err := s.rdb.Get(ctx, keySecret+secretHash).Bytes()
	return decode(raw, err)
}

// ByCode loads a pairing by the code the owner typed.
func (s *PairingStore) ByCode(ctx context.Context, code string) (*model.Pairing, error) {
	h, err := s.rdb.Get(ctx, keyCode+code).Result()
	if errors.Is(err, redis.Nil) {
		return nil, runner.ErrPairNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get pairing code: %w", err)
	}
	return s.BySecretHash(ctx, h)
}

// SaveDecision stores p's decision only while the stored pairing is still
// pending, keeping the expiry (KEEPTTL). WATCH makes the check and the write
// one step: of two concurrent approve/deny clicks exactly one wins and the
// other gets runner.ErrPairDecided, instead of the later one silently
// overwriting the earlier (HERO-215). A pairing that expired meanwhile is not
// brought back (runner.ErrPairNotFound).
func (s *PairingStore) SaveDecision(ctx context.Context, p *model.Pairing) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("marshal pairing: %w", err)
	}
	key := keySecret + p.SecretHash
	err = s.rdb.Watch(ctx, func(tx *redis.Tx) error {
		cur, derr := decode(tx.Get(ctx, key).Bytes())
		if derr != nil {
			return derr
		}
		if cur.State != model.PairPending {
			return runner.ErrPairDecided
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.SetArgs(ctx, key, raw, redis.SetArgs{KeepTTL: true, Mode: "XX"})
			return nil
		})
		return err
	}, key)
	if errors.Is(err, redis.TxFailedErr) {
		return runner.ErrPairDecided // someone else wrote between our read and write
	}
	if err != nil {
		var xe *errx.Error
		if errors.As(err, &xe) {
			return err
		}
		return fmt.Errorf("save pairing: %w", err)
	}
	return nil
}

// Take reads and deletes the pairing (GETDEL), so an approval is collected
// once even if the machine polls twice at the same moment.
func (s *PairingStore) Take(ctx context.Context, secretHash string) (*model.Pairing, error) {
	raw, err := s.rdb.GetDel(ctx, keySecret+secretHash).Bytes()
	p, err := decode(raw, err)
	if err != nil {
		return nil, err
	}
	if derr := s.rdb.Del(ctx, keyCode+p.Code).Err(); derr != nil {
		// The code key expires by itself; a leftover only points at nothing.
		return p, nil //nolint:nilerr // see comment
	}
	return p, nil
}

func decode(raw []byte, err error) (*model.Pairing, error) {
	if errors.Is(err, redis.Nil) {
		return nil, runner.ErrPairNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get pairing: %w", err)
	}
	var p model.Pairing
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("decode pairing: %w", err)
	}
	return &p, nil
}
