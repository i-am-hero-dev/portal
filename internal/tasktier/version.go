package tasktier

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// Version is a short content hash of a set: the same tiers give the same
// version wherever they were read from, any edit gives a new one. A result
// stored with a version can later be told from one computed under other rules.
// It hashes the parsed set, not the file text, so comments and layout in a
// tier.yaml do not change it.
func (s Set) Version() string {
	raw, err := json.Marshal(s) // plain structs: cannot fail
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:12]
}
