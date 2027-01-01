package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/pkg/tenant"
)

// purposeIDKey binds a sealed key to its field; its record is the project.
const purposeIDKey = "secscan.id_key"

// idKey is the key of the path ids of a project. The first scan that needs it makes it. Of
// two at once one stores its own and both use that.
func (s *Scanner) idKey(ctx context.Context, projectID bson.ObjectID) ([]byte, error) {
	scan, err := s.Store.Get(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if scan.IDKey == "" {
		fresh := make([]byte, sha256.Size)
		if _, err = rand.Read(fresh); err != nil {
			return nil, fmt.Errorf("make the key of the path ids: %w", err)
		}
		sealed, serr := s.Keys.Seal(hex.EncodeToString(fresh), purposeIDKey, projectID.Hex())
		if serr != nil {
			return nil, fmt.Errorf("seal the key of the path ids: %w", serr)
		}
		if err = s.Store.SetIDKey(ctx, projectID, "", sealed); err != nil && !errors.Is(err, secscan.ErrMoved) {
			return nil, err
		}
		if scan, err = s.Store.Get(ctx, projectID); err != nil {
			return nil, err
		}
	}
	// Never a new one in the place of a key that does not open: every finding that is read
	// again would be stored twice.
	key, err := s.Keys.Open(scan.IDKey, purposeIDKey, projectID.Hex())
	if err != nil {
		return nil, fmt.Errorf("%w: %w", secscan.ErrKey, err)
	}
	return []byte(key), nil
}

// ResealKeys seals the keys of all projects with the current encryption key, so that the one
// before can be dropped, and names those that do not open. The keys themselves stay. One that fails does not stop the others.
func (s *Scanner) ResealKeys(ctx context.Context) error {
	scans, err := s.Store.WithIDKey(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for i := range scans {
		scan := &scans[i]
		// Opened also when it names the current key: another key may have got the same id.
		_, err := s.Keys.Open(scan.IDKey, purposeIDKey, scan.ProjectID.Hex())
		if err == nil && !s.Keys.NeedsRewrite(scan.IDKey) {
			continue
		}
		var sealed string
		if err == nil {
			sealed, err = s.Keys.Rewrite(scan.IDKey, purposeIDKey, scan.ProjectID.Hex())
		}
		if err == nil {
			err = s.Store.SetIDKey(tenant.Set(ctx, scan.TenantID), scan.ProjectID, scan.IDKey, sealed)
		}
		if err != nil && !errors.Is(err, secscan.ErrMoved) { // moved: another waiter did it
			failed = append(failed, fmt.Errorf("key of the path ids of project %s: %w", scan.ProjectID.Hex(), err))
		}
	}
	return errors.Join(failed...)
}

// pathID is the same for the same path in a project and says nothing about it without the key.
func pathID(key []byte, projectID bson.ObjectID, path string) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("security scan\x00" + projectID.Hex() + "\x00" + path))
	return hex.EncodeToString(h.Sum(nil))
}
