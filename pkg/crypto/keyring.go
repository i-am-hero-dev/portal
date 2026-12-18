package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Keyring encrypts stored secrets with a key id and a binding to their place
// (HERO-268). The plain Encrypt/Decrypt of this package had neither:
//
//   - no key id, so ENCRYPTION_KEY could never be rotated (every value in the
//     database had to open with the one key);
//   - no associated data, so someone with write access to MongoDB could copy
//     the ciphertext of one secret (an inbound hook's signing secret) into
//     another field or record and the app would decrypt and use it there.
//
// A sealed value is "v1:<key id>:<base64 nonce|ciphertext>". The associated
// data is the purpose (which field) and the record (which document), so a
// value only opens in the place it was written for. ':' never occurs in
// base64, so a value written by the old Encrypt (bare base64) is told apart
// and only OpenLegacy, used by the migration that rewrites them, accepts it.
type Keyring struct {
	currentID string
	keys      map[string][]byte // key id -> 32-byte AES-256 key
}

// sealPrefix marks the format; a new format gets a new prefix.
const sealPrefix = "v1:"

// keyIDPattern keeps ids short and free of the ':' separator.
var keyIDPattern = regexp.MustCompile(`^[a-z0-9_-]{1,16}$`)

// ErrNoKeyring is returned by a nil keyring (no valid ENCRYPTION_KEY in a
// dev setup): storing or reading a secret fails instead of panicking.
var ErrNoKeyring = errors.New("crypto: no valid ENCRYPTION_KEY")

// ErrLegacyFormat is returned by Open for a value without a key id: it was
// written by the old Encrypt and must be rewritten by the migration first.
var ErrLegacyFormat = errors.New("crypto: value has no key id (legacy format)")

// NewKeyring builds a keyring that seals with currentID and opens with it or
// any of the old keys (id -> key), so values written before a rotation still
// open until they are rewritten.
func NewKeyring(currentID string, current []byte, old map[string][]byte) (*Keyring, error) {
	k := &Keyring{currentID: currentID, keys: map[string][]byte{}}
	if err := k.add(currentID, current); err != nil {
		return nil, err
	}
	for id, key := range old {
		if id == currentID {
			return nil, fmt.Errorf("crypto: old key id %q is the current id", id)
		}
		if err := k.add(id, key); err != nil {
			return nil, err
		}
	}
	return k, nil
}

func (k *Keyring) add(id string, key []byte) error {
	if !keyIDPattern.MatchString(id) {
		return fmt.Errorf("crypto: key id %q must match %s", id, keyIDPattern)
	}
	if len(key) != 32 {
		return fmt.Errorf("crypto: key %q must be 32 bytes, got %d", id, len(key))
	}
	k.keys[id] = key
	return nil
}

// CurrentID is the id new values are sealed with.
// A nil keyring has none ("").
func (k *Keyring) CurrentID() string {
	if k == nil {
		return ""
	}
	return k.currentID
}

// associated is the data GCM authenticates but does not encrypt. The NUL
// separators keep ("a", "b:c") and ("a:b", "c") apart.
func associated(purpose, record string) []byte {
	return []byte("iamhero\x00" + purpose + "\x00" + record)
}

// Seal encrypts plaintext for purpose (the field, e.g. "webhook.secret") and
// record (the document, e.g. its id) with the current key.
func (k *Keyring) Seal(plaintext, purpose, record string) (string, error) {
	if k == nil {
		return "", ErrNoKeyring
	}
	gcm, err := newGCM(k.keys[k.currentID])
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	out := gcm.Seal(nonce, nonce, []byte(plaintext), associated(purpose, record))
	return sealPrefix + k.currentID + ":" + base64.StdEncoding.EncodeToString(out), nil
}

// Open decrypts a value sealed for the same purpose and record, with whichever
// known key its id names. A legacy value gives ErrLegacyFormat; a value moved
// from another field or record fails authentication.
func (k *Keyring) Open(sealed, purpose, record string) (string, error) {
	if k == nil {
		return "", ErrNoKeyring
	}
	if !strings.HasPrefix(sealed, sealPrefix) {
		return "", ErrLegacyFormat
	}
	id, body, ok := strings.Cut(strings.TrimPrefix(sealed, sealPrefix), ":")
	if !ok {
		return "", errors.New("crypto: malformed sealed value")
	}
	key, known := k.keys[id]
	if !known {
		return "", fmt.Errorf("crypto: unknown key id %q", id)
	}
	data, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		return "", fmt.Errorf("decode base64: %w", err)
	}
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}
	if len(data) < gcm.NonceSize() {
		return "", errors.New("crypto: ciphertext too short")
	}
	nonce, ct := data[:gcm.NonceSize()], data[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ct, associated(purpose, record))
	if err != nil {
		return "", fmt.Errorf("decrypt: %w", err)
	}
	return string(plain), nil
}

// OpenLegacy decrypts a value written by the old Encrypt (no key id, no
// associated data), trying the current key and then the old ones. Only the
// migration that rewrites legacy values calls it.
func (k *Keyring) OpenLegacy(value string) (string, error) {
	if k == nil {
		return "", ErrNoKeyring
	}
	if value == "" || strings.HasPrefix(value, sealPrefix) {
		return "", errors.New("crypto: not a legacy value")
	}
	lastErr := errors.New("crypto: no keys")
	for _, id := range k.order() {
		plain, err := Decrypt(value, k.keys[id])
		if err == nil {
			return plain, nil
		}
		lastErr = err
	}
	return "", lastErr
}

// NeedsRewrite reports whether a stored value should be rewritten: it is in
// the legacy format or sealed with a key other than the current one.
// A nil keyring cannot rewrite anything, so nothing needs it.
func (k *Keyring) NeedsRewrite(value string) bool {
	if k == nil {
		return false
	}
	if value == "" {
		return false
	}
	return !strings.HasPrefix(value, sealPrefix+k.currentID+":")
}

// Rewrite returns value sealed with the current key for purpose and record,
// whether it was legacy or sealed with an old key; a value already under the
// current key comes back unchanged.
func (k *Keyring) Rewrite(value, purpose, record string) (string, error) {
	if k == nil {
		return "", ErrNoKeyring
	}
	if !k.NeedsRewrite(value) {
		return value, nil
	}
	var plain string
	var err error
	if strings.HasPrefix(value, sealPrefix) {
		plain, err = k.Open(value, purpose, record)
	} else {
		plain, err = k.OpenLegacy(value)
	}
	if err != nil {
		return "", err
	}
	return k.Seal(plain, purpose, record)
}

// order is the current id first, then the rest (map order does not matter
// for correctness, only for which key is tried first).
func (k *Keyring) order() []string {
	ids := []string{k.currentID}
	for id := range k.keys {
		if id != k.currentID {
			ids = append(ids, id)
		}
	}
	return ids
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm: %w", err)
	}
	return gcm, nil
}
